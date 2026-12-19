// Copyright 2023 The LUCI Authors.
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

package rpc

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/proto/mask"

	"go.chromium.org/luci/config_service/internal/common"
	"go.chromium.org/luci/config_service/internal/model"
	pb "go.chromium.org/luci/config_service/proto"
)

const (
	// maxRawContentSize is the max allowed raw content size per config in rpc
	// responses. Any size larger than it will be responded with a GCS signed url.
	maxRawContentSize = 30 * 1024 * 1024

	// maxConfigPathLen is the maximum allowed byte length of a config file path.
	// It is well below Datastore's 6 KiB entity key limit and 1,500-byte indexed
	// string property limit.
	maxConfigPathLen = 1024

	// maxErrValueLen is the maximum byte length of an untrusted request value
	// echoed in a validation error message.
	maxErrValueLen = 128
)

// defaultConfigSetMask is the default mask used for ConfigSet related RPCs.
var defaultConfigSetMask = mask.MustFromReadMask(&pb.ConfigSet{}, "name", "url", "revision")

// defaultReimportConfigSetMask is the default mask used for ReimportConfigSet.
var defaultReimportConfigSetMask = mask.MustFromReadMask(&pb.ConfigSet{}, "name", "url", "revision", "last_import_attempt")

// validatePath validates path in rpc requests.
func validatePath(p string) error {
	if p == "" {
		return errors.New("not specified")
	}
	if len(p) > maxConfigPathLen {
		return errors.Fmt("too long (%d bytes, max %d)", len(p), maxConfigPathLen)
	}
	if path.IsAbs(p) {
		return errors.New("must not be absolute")
	}
	if strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		return errors.New("should not start with './' or '../'")
	}
	return nil
}

// isValidSHA256 reports whether s is a 64-character hex-encoded SHA-256 digest.
func isValidSHA256(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// truncateForErr truncates s to at most maxErrValueLen bytes (without
// splitting a UTF-8 rune) for inclusion in error messages, preventing
// arbitrarily large request fields from being echoed in gRPC errors or logs.
func truncateForErr(s string) string {
	if len(s) <= maxErrValueLen {
		return s
	}
	n := maxErrValueLen
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}

// toConfigMask converts the given field mask for Config proto to a config mask.
func toConfigMask(fields *fieldmaskpb.FieldMask) (*mask.Mask, error) {
	// Convert "content" path to "raw_content" and "signed_url", as "content" is
	// 'oneof' field type and the mask lib hasn't supported to parse it yet.
	if fieldSet := stringset.NewFromSlice(fields.GetPaths()...); fieldSet.Has("content") {
		fieldSet.Del("content")
		fieldSet.Add("raw_content")
		fieldSet.Add("signed_url")
		fields.Paths = fieldSet.ToSlice()
	}
	return mask.FromFieldMask(fields, &pb.Config{})
}

// toConfigSetMask converts the given field mask for ConfigSet proto to a
// ConfigSet mask using defaultConfigSetMask if fields is empty.
func toConfigSetMask(fields *fieldmaskpb.FieldMask) (*mask.Mask, error) {
	return toConfigSetMaskWithDefault(fields, defaultConfigSetMask)
}

// toConfigSetMaskWithDefault converts the given field mask for ConfigSet proto
// to a ConfigSet mask, falling back to def if fields is empty.
func toConfigSetMaskWithDefault(fields *fieldmaskpb.FieldMask, def *mask.Mask) (*mask.Mask, error) {
	if len(fields.GetPaths()) == 0 {
		return def, nil
	}
	return mask.FromFieldMask(fields, &pb.ConfigSet{})
}

// toConfigPb converts *model.File to Config proto, excluding its content.
func toConfigPb(cs string, f *model.File) *pb.Config {
	return &pb.Config{
		ConfigSet:     cs,
		Path:          f.Path,
		ContentSha256: f.ContentSHA256,
		Size:          f.Size,
		Revision:      f.Revision.StringID(),
		Url:           common.GitilesURL(f.Location.GetGitilesLocation()),
	}
}

// toConfigSetPb converts *model.ConfigSet to ConfigSet proto.
func toConfigSetPb(cs *model.ConfigSet) *pb.ConfigSet {
	if cs == nil {
		return nil
	}
	return &pb.ConfigSet{
		Name: string(cs.ID),
		Url:  common.GitilesURL(cs.Location.GetGitilesLocation()),
		Revision: &pb.ConfigSet_Revision{
			Id:             cs.LatestRevision.ID,
			Url:            common.GitilesURL(cs.LatestRevision.Location.GetGitilesLocation()),
			CommitterEmail: cs.LatestRevision.CommitterEmail,
			AuthorEmail:    cs.LatestRevision.AuthorEmail,
			Timestamp:      timestamppb.New(cs.LatestRevision.CommitTime),
		},
	}
}

// toImportAttempt converts *model.ImportAttempt to ConfigSet_Attempt proto.
func toImportAttempt(attempt *model.ImportAttempt) *pb.ConfigSet_Attempt {
	if attempt == nil {
		return nil
	}
	return &pb.ConfigSet_Attempt{
		Message: attempt.Message,
		Success: attempt.Success,
		Revision: &pb.ConfigSet_Revision{
			Id:             attempt.Revision.ID,
			Url:            common.GitilesURL(attempt.Revision.Location.GetGitilesLocation()),
			CommitterEmail: attempt.Revision.CommitterEmail,
			AuthorEmail:    attempt.Revision.AuthorEmail,
			Timestamp:      timestamppb.New(attempt.Revision.CommitTime),
		},
		ValidationResult: attempt.ValidationResult,
	}
}
