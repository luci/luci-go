// Copyright 2015 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cipd

import (
	"context"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/context/ctxhttp"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/retry/transient"

	"go.chromium.org/luci/cipd/client/cipd/ui"
	"go.chromium.org/luci/cipd/common/cipderr"
)

const (
	// uploadChunkSize is the max size of a single PUT HTTP request during upload.
	uploadChunkSize int64 = 4 * 1024 * 1024
	// uploadMaxErrors is the number of transient errors after which upload is aborted.
	uploadMaxErrors = 20
	// downloadMaxAttempts is how many consecutive non-progress errors are
	// tolerated before aborting a download.
	downloadMaxAttempts = 10
	// downloadMaxTotalAttempts caps total HTTP attempts across resumed chunks so
	// trickle responses cannot loop indefinitely.
	downloadMaxTotalAttempts = 100
)

func isTemporaryNetError(err error) bool {
	// net/http.Client seems to be wrapping errors into *url.Error. Unwrap if so.
	if uerr, ok := err.(*url.Error); ok {
		err = uerr.Err
	}
	// TODO(vadimsh): Figure out how to recognize dial timeouts, read timeouts,
	// etc. For now all network related errors that end up here are considered
	// temporary.
	switch err {
	case context.Canceled, context.DeadlineExceeded:
		return false
	default:
		return true
	}
}

// isTemporaryHTTPError returns true for HTTP status codes that indicate
// a temporary error that may go away if request is retried.
func isTemporaryHTTPError(statusCode int) bool {
	return statusCode >= http.StatusInternalServerError ||
		statusCode == http.StatusRequestTimeout ||
		statusCode == http.StatusTooManyRequests
}

type storage interface {
	upload(ctx context.Context, url string, data io.ReadSeeker) error
	download(ctx context.Context, url string, output io.Writer, h hash.Hash) error
}

// storageImpl implements 'storage' via Google Storage signed URLs.
type storageImpl struct {
	chunkSize int64
	userAgent string
	client    *http.Client
}

// Google Storage resumable upload protocol.
// See https://cloud.google.com/storage/docs/concepts-techniques#resumable

func (s *storageImpl) upload(ctx context.Context, url string, data io.ReadSeeker) error {
	activity := ui.CurrentActivity(ctx)

	// Grab the total length of the file.
	length, err := data.Seek(0, io.SeekEnd)
	if err != nil {
		return cipderr.IO.Apply(errors.Fmt("seeking instance file: %w", err))
	}
	_, err = data.Seek(0, io.SeekStart)
	if err != nil {
		return cipderr.IO.Apply(errors.Fmt("seeking instance file: %w", err))
	}

	// Offset of data known to be persisted in the storage or -1 if needed to ask
	// Google Storage for it.
	offset := int64(0)
	// Number of transient errors reported so far.
	errs := 0

	// Called when some new data is uploaded.
	reportProgress := func(title string, offset int64) {
		activity.Progress(ctx, title, ui.UnitBytes, offset, length)
	}

	// Called when transient error happens.
	reportTransientError := func() {
		// Need to query for latest uploaded offset to resume.
		errs++
		offset = -1
		if err := ctx.Err(); err == nil {
			if errs < uploadMaxErrors {
				logging.Warningf(ctx, "Transient error, retrying...")
				clock.Sleep(ctx, 2*time.Second)
			}
		}
	}

	for errs < uploadMaxErrors {
		// Context canceled?
		if err := ctx.Err(); err != nil {
			return err
		}

		// Grab latest uploaded offset if not known.
		if offset == -1 {
			logging.Infof(ctx, "Resuming...")
			offset, err = s.getNextOffset(ctx, url, length)
			if transient.Tag.In(err) {
				reportTransientError()
				continue
			}
			if err != nil {
				return cipderr.CAS.Apply(errors.Fmt("resuming upload: %w", err))
			}
			if offset == length {
				return nil
			}
		}

		// Length of a chunk to upload.
		chunk := s.chunkSize
		if chunk > length-offset {
			chunk = length - offset
		}

		// Upload the chunk.
		reportProgress("Uploading", offset)
		if _, err := data.Seek(offset, io.SeekStart); err != nil {
			return cipderr.IO.Apply(errors.Fmt("seeking instance file: %w", err))
		}
		r, err := http.NewRequest("PUT", url, io.LimitReader(data, chunk))
		if err != nil {
			return cipderr.CAS.Apply(errors.Fmt("initializing PUT request: %w", err))
		}
		rangeHeader := fmt.Sprintf("bytes %d-%d/%d", offset, offset+chunk-1, length)
		r.Header.Set("Content-Range", rangeHeader)
		r.Header.Set("Content-Length", fmt.Sprintf("%d", chunk))
		r.Header.Set("User-Agent", s.userAgent)
		resp, err := ctxhttp.Do(ctx, s.client, r)
		if err != nil {
			if isTemporaryNetError(err) {
				reportTransientError()
				continue
			}
			return cipderr.CAS.Apply(errors.Fmt("upload failed: %w", err))
		}
		resp.Body.Close()

		// Partially or fully uploaded.
		if resp.StatusCode == http.StatusPermanentRedirect || resp.StatusCode == http.StatusOK {
			offset += chunk
			if offset == length {
				reportProgress("Uploading", offset)
				return nil
			}
			continue
		}

		// Transient error.
		if isTemporaryHTTPError(resp.StatusCode) {
			reportTransientError()
			continue
		}

		// Fatal error.
		return cipderr.CAS.Apply(errors.Fmt("unexpected response during file upload: HTTP %d", resp.StatusCode))
	}

	return cipderr.CAS.Apply(errors.
		New("failed to upload after multiple attempts"))
}

// getNextOffset queries the storage for size of persisted data.
func (s *storageImpl) getNextOffset(ctx context.Context, url string, length int64) (offset int64, err error) {
	r, err := http.NewRequest("PUT", url, nil)
	if err != nil {
		return offset, err
	}
	r.Header.Set("Content-Range", fmt.Sprintf("bytes */%d", length))
	r.Header.Set("Content-Length", "0")
	r.Header.Set("User-Agent", s.userAgent)
	resp, err := ctxhttp.Do(ctx, s.client, r)
	if err != nil {
		if isTemporaryNetError(err) {
			err = transient.Tag.Apply(err)
		}
		return offset, err
	}
	resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		// Fully uploaded.
		offset = length
	} else if resp.StatusCode == http.StatusPermanentRedirect {
		// Partially uploaded, extract last uploaded offset from Range header.
		rangeHeader := resp.Header.Get("Range")
		if rangeHeader != "" {
			_, err = fmt.Sscanf(rangeHeader, "bytes=0-%d", &offset)
			if err == nil {
				// |offset| is an *offset* of a last uploaded byte, not the data length.
				offset++
			}
		}
	} else if isTemporaryHTTPError(resp.StatusCode) {
		err = transient.Tag.Apply(errors.Fmt("got HTTP %d when querying for uploaded offset", resp.StatusCode))
	} else {
		err = errors.Fmt("unexpected response (HTTP %d) when querying for uploaded offset", resp.StatusCode)
	}
	return offset, err
}

// writeErrWriter records the first write error from the underlying writer so
// callers can distinguish output write failures from upstream read failures.
type writeErrWriter struct {
	w   io.Writer
	err error
}

func (w *writeErrWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil && w.err == nil {
		w.err = err
	}
	return n, err
}

func (s *storageImpl) download(ctx context.Context, url string, output io.Writer, h hash.Hash) error {
	ow := &writeErrWriter{w: output}
	mw := io.MultiWriter(ow, h)

	var out io.Writer
	var cancel func()
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()

	// TODO(iannucci): Implement parallel downloads? In theory cipd should
	// already achieve download parallelism during `ensure` operations which
	// request multiple packages to be installed. However this can break down in
	// practice:
	//   * Environments which call cipd pkg-fetch or ensure/export with only one
	//     package.
	//   * Situations where one package is MUCH larger than the rest (so we end up
	//     waiting, pulling down bytes through a single TCP stream).
	//
	// However, this would need to be implemented carefully because we still
	// need to update the checksum state (and we wouldn't be able to do this
	// without buffering). However, we could potentially implement something like
	// an N-chunk 'leapfrog' system where we allow N downloaders which save the
	// next N chunks into memory buffers - when those chunks complete, we flush
	// them through the hash and writer (and this will then free up a slot for
	// the next chunk).
	//
	// We should be able to do this by just *assuming* that we can fetch chunk
	// sizes of e.g. 2MB. GCS should give us back a 206 if it has some or all of
	// the chunk (and it's Content-Length header will tell us the TOTAL size).
	// Then if there is more, we can issue additional chunk requests based off
	// the original Content-Length response header.
	//
	// This would need to have a configurable chunk size, as well as maximum
	// parallelism across all `download` calls (including 1 to indicate no
	// parallelism). This means that storageImpl will need to have a semaphore of
	// sorts for download calls to borrow chunks against this per-process limit
	// (maybe we can pre-factor the process wide download parallelism limit into
	// a safe semaphore we can share between both top-level download attempts as
	// well as additional chunks-in-a-download. This would allow you to tightly
	// control how much extra memory is used for buffering. These should be
	// controllable at the CLI via envvars. Each chunk will need to do its own
	// partial retries, which probably means the guts of this download function
	// should be refactored. If any chunk runs out of retries, we should fail the
	// whole download.

	// reportTransientError logs the error and sleep few seconds.
	reportTransientError := func(msg string, args ...any) {
		if err := ctx.Err(); err != nil {
			return
		}
		logging.Warningf(ctx, msg, args...)
		clock.Sleep(ctx, 2*time.Second)
	}

	var fetchedSoFar int64
	totalSize := int64(-1)
	noProgressErrs := 0

	// Download the actual data (several attempts).
	for range downloadMaxTotalAttempts {
		if noProgressErrs >= downloadMaxAttempts {
			break
		}

		// Context canceled?
		if err := ctx.Err(); err != nil {
			return err
		}

		// Send the request.
		logging.Infof(ctx, "Connecting...")
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return cipderr.CAS.Apply(errors.Fmt("initializing GET request: %w", err))
		}
		req.Header.Set("User-Agent", s.userAgent)
		if fetchedSoFar > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", fetchedSoFar))
		}
		resp, err := ctxhttp.Do(ctx, s.client, req)
		if err != nil {
			if isTemporaryNetError(err) {
				noProgressErrs++
				reportTransientError("Failed to connect: %s", err)
				continue
			}
			return cipderr.CAS.Apply(errors.Fmt("download failed: %w", err))
		}

		// Transient error, retry.
		if isTemporaryHTTPError(resp.StatusCode) {
			resp.Body.Close()
			noProgressErrs++
			reportTransientError("Transient HTTP error %d", resp.StatusCode)
			continue
		}

		// Handle 416 if a previous attempt already received every byte before
		// encountering a stream close error.
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && fetchedSoFar > 0 {
			contentRange := resp.Header.Get("Content-Range")
			_ = resp.Body.Close()
			if (totalSize >= 0 && fetchedSoFar == totalSize) || contentRange == fmt.Sprintf("bytes */%d", fetchedSoFar) {
				return nil
			}
			return cipderr.CAS.Apply(errors.Fmt("storage server replied with HTTP code %d", resp.StatusCode))
		}

		// Fatal error, abort.
		if resp.StatusCode >= 400 {
			_ = resp.Body.Close()
			return cipderr.CAS.Apply(errors.Fmt("storage server replied with HTTP code %d", resp.StatusCode))
		}

		// Validate status and Content-Range so we never append out-of-sync bytes.
		if fetchedSoFar == 0 {
			if resp.StatusCode != http.StatusOK {
				_ = resp.Body.Close()
				return cipderr.CAS.Apply(errors.Fmt("unexpected HTTP status %d on initial download", resp.StatusCode))
			}
			if resp.ContentLength >= 0 {
				totalSize = resp.ContentLength
			}
		} else {
			if resp.StatusCode != http.StatusPartialContent {
				_ = resp.Body.Close()
				return cipderr.CAS.Apply(errors.Fmt("unexpected HTTP status %d when resuming download at offset %d", resp.StatusCode, fetchedSoFar))
			}
			crHeader := resp.Header.Get("Content-Range")
			if !strings.HasPrefix(crHeader, fmt.Sprintf("bytes %d-", fetchedSoFar)) {
				_ = resp.Body.Close()
				return cipderr.CAS.Apply(errors.Fmt("unexpected Content-Range %q when resuming download at offset %d", crHeader, fetchedSoFar))
			}
		}

		if out == nil {
			out, _, cancel = ui.MonitorWriter(ctx, mw, "Fetching", totalSize)
		}

		// Try to fetch (will close resp.Body when done).
		written, err := io.Copy(out, resp.Body)
		resp.Body.Close()
		if ow.err != nil {
			return cipderr.IO.Apply(errors.Fmt("writing to the output instance file: %w", ow.err))
		}
		fetchedSoFar += written
		if err != nil {
			if written > 0 {
				noProgressErrs = 0
			} else {
				noProgressErrs++
			}
			reportTransientError("Transient error: %s", err)
			continue
		}

		// Success.
		return nil
	}

	return cipderr.CAS.Apply(errors.New("failed to download after multiple attempts"))
}
