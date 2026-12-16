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

// Package cipd implements client side of Chrome Infra Package Deployer.
//
// Binary package file format (in free form representation):
//
//	<binary package> := <zipped data>
//	<zipped data> := DeterministicZip(<all input files> + <manifest json>)
//	<manifest json> := File{
//	  name: ".cipdpkg/manifest.json",
//	  data: JSON({
//	    "FormatVersion": "1",
//	    "PackageName": <name of the package>
//	  }),
//	}
//	DeterministicZip = zip archive with deterministic ordering of files and stripped timestamps
//
// Main package data (<zipped data> above) is deterministic, meaning its content
// depends only on inputs used to built it (byte to byte): contents and names of
// all files added to the package (plus 'executable' file mode bit) and
// a package name (and all other data in the manifest).
//
// Binary package data MUST NOT depend on a timestamp, hostname of machine that
// built it, revision of the source code it was built from, etc. All that
// information will be distributed as a separate metadata packet associated with
// the package when it gets uploaded to the server.
//
// TODO: expand more when there's server-side package data model (labels
// and stuff).
package cipd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/prototext"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/retry"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/system/environ"
	"go.chromium.org/luci/grpc/prpc"
	"go.chromium.org/luci/hardcoded/chromeinfra"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	casgrpcpb "go.chromium.org/luci/cipd/api/cipd/v1/caspb/grpcpb"
	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	repogrpcpb "go.chromium.org/luci/cipd/api/cipd/v1/repopb/grpcpb"
	"go.chromium.org/luci/cipd/client/cipd/configpb"
	"go.chromium.org/luci/cipd/client/cipd/deployer"
	"go.chromium.org/luci/cipd/client/cipd/digests"
	"go.chromium.org/luci/cipd/client/cipd/ensure"
	"go.chromium.org/luci/cipd/client/cipd/fs"
	"go.chromium.org/luci/cipd/client/cipd/internal"
	"go.chromium.org/luci/cipd/client/cipd/pkg"
	"go.chromium.org/luci/cipd/client/cipd/platform"
	"go.chromium.org/luci/cipd/client/cipd/plugin"
	"go.chromium.org/luci/cipd/client/cipd/proxyclient"
	"go.chromium.org/luci/cipd/client/cipd/reader"
	"go.chromium.org/luci/cipd/client/cipd/template"
	"go.chromium.org/luci/cipd/client/cipd/ui"
	"go.chromium.org/luci/cipd/common"
	"go.chromium.org/luci/cipd/common/cipderr"
	"go.chromium.org/luci/cipd/version"
)

const (
	// CASFinalizationTimeout is how long to wait for CAS service to finalize
	// the upload in RegisterInstance.
	CASFinalizationTimeout = 5 * time.Minute

	// SetRefTimeout is how long to wait for an instance to be processed when
	// setting a ref in SetRefWhenReady.
	SetRefTimeout = 3 * time.Minute

	// TagAttachTimeout is how long to wait for an instance to be processed when
	// attaching tags in AttachTagsWhenReady.
	TagAttachTimeout = 3 * time.Minute

	// MetadataAttachTimeout is how long to wait for an instance to be processed
	// when attaching metadata in AttachMetadataWhenReady.
	MetadataAttachTimeout = 3 * time.Minute

	// DefaultParallelDownloads is a default value for CIPD_PARALLEL_DOWNLOADS.
	//
	// See ParallelDownloads client option.
	DefaultParallelDownloads = 4

	// instancesSubdir is the subdirectory in the cipd cache directory for
	// the instance cache.
	instancesSubdir = "instances"
)

// Environment variable definitions
const (
	EnvConfigFile          = "CIPD_CONFIG_FILE"
	EnvCacheDir            = "CIPD_CACHE_DIR"
	EnvReadOnlyCacheDir    = "CIPD_READ_ONLY_CACHE_DIR"
	EnvWriteCacheDir       = "CIPD_WRITE_CACHE_DIR"
	EnvSkipRemoteUpload    = "CIPD_SKIP_REMOTE_UPLOAD"
	EnvHTTPUserAgentPrefix = "CIPD_HTTP_USER_AGENT_PREFIX"
	EnvMaxThreads          = "CIPD_MAX_THREADS"
	EnvParallelDownloads   = "CIPD_PARALLEL_DOWNLOADS"
	EnvAdmissionPlugin     = "CIPD_ADMISSION_PLUGIN"
	EnvCIPDServiceURL      = "CIPD_SERVICE_URL"
	EnvCIPDProxyURL        = "CIPD_PROXY_URL"
	EnvCIPDDisableNetwork  = "CIPD_DISABLE_NETWORK"
)

var (
	// ClientPackage is a package with the CIPD client. Used during self-update.
	ClientPackage = "infra/tools/cipd/${platform}"
	// UserAgent is HTTP user agent string for CIPD client.
	UserAgent = "cipd 2.10.5"
)

func init() {
	ver, err := version.GetStartupVersion()
	if err != nil || ver.InstanceID == "" {
		UserAgent += fmt.Sprintf(" (%s)", platform.CurrentPlatform())
		return
	}
	UserAgent += fmt.Sprintf(" (%s@%s)", ver.PackageName, ver.InstanceID)
}

var (
	// KnownServiceHosts is the set of hostnames which the client is willing to
	// authenticate to by default.
	KnownServiceHosts = stringset.NewFromSlice(
		"chrome-infra-packages.appspot.com",
		"chrome-infra-packages-dev.appspot.com",
	)
)

// ModifyAuthOpts returns a copy of authOpts with CIPD client defaults applied,
// restricting authentication (over HTTPS) to [KnownServiceHosts] plus any hosts
// already present in authOpts.RestrictToHosts.
func ModifyAuthOpts(authOpts auth.Options) auth.Options {
	hosts := KnownServiceHosts.Dup()
	hosts.AddAll(authOpts.RestrictToHosts)
	authOpts.RestrictToHosts = hosts.ToSortedSlice()
	return authOpts
}

// UploadSession describes open CAS upload session.
type UploadSession struct {
	// ID identifies upload session in the backend.
	ID string
	// URL is where to upload the data to.
	URL string
}

// DescribeInstanceOpts is passed to DescribeInstance.
type DescribeInstanceOpts struct {
	DescribeRefs       bool // if true, will fetch all refs pointing to the instance
	DescribeTags       bool // if true, will fetch all tags attached to the instance
	DescribeProcessors bool // if true, will fetch processor state for the instance
	DescribeMetadata   bool // if true, will fetch all metadata attached to the instance

	RequireInfo bool // if true, makes info details a hard requirement.

	// if true, will silently drop requested details the caller has no access to
	// rather than failing with permission denied.
	OmitUnpermittedDetails bool
}

// Client provides high-level CIPD client interface. Thread safe.
type Client interface {
	// Options is fully populated ClientOptions the client was created with.
	Options() ClientOptions

	// Close terminates plugins started by the client.
	//
	// Should be used to cleanly shutdown the client when using plugins.
	Close(ctx context.Context)

	// BeginBatch makes the client enter into a "batch mode".
	//
	// In this mode various cleanup and cache updates, usually performed right
	// away, are deferred until 'EndBatch' call.
	//
	// This is an optimization. Use it if you plan to call a bunch of Client
	// methods in a short amount of time (parallel or sequentially).
	//
	// Batches can be nested.
	BeginBatch(ctx context.Context)

	// EndBatch ends a batch started with BeginBatch.
	//
	// EndBatch does various delayed maintenance tasks (like cache updates, trash
	// cleanup and so on). This is best-effort operations, and thus this method
	// doesn't return an errors.
	//
	// See also BeginBatch doc for more details.
	EndBatch(ctx context.Context)

	// FetchACL returns a list of PackageACL objects (parent paths first).
	//
	// Together they define the access control list for the given package prefix.
	FetchACL(ctx context.Context, prefix string) ([]PackageACL, error)

	// ModifyACL applies a set of PackageACLChanges to a package prefix ACL.
	ModifyACL(ctx context.Context, prefix string, changes []PackageACLChange) error

	// FetchRoles returns all roles the caller has in the given package prefix.
	//
	// Understands roles inheritance, e.g. if the caller is OWNER, the return
	// value will list all roles implied by being an OWNER (e.g. READER, WRITER,
	// ...).
	FetchRoles(ctx context.Context, prefix string) ([]string, error)

	// FetchRolesOnBehalfOf returns all roles the given user has in the given package prefix.
	//
	// This works the same way as FetchRoles, except:
	//   * The caller requires the same permission as GetPrefixMetadata.
	//   * Uses the given id identity.Identity, rather than the caller's
	//   identity, for determining the returned Roles.
	FetchRolesOnBehalfOf(ctx context.Context, prefix string, id identity.Identity) ([]string, error)

	// FetchPermissions returns the caller's permissions and (when permitted)
	// access control metadata and grant origins for the given package prefix.
	FetchPermissions(ctx context.Context, prefix string) (*PrefixPermissions, error)

	// ResolveVersion converts an instance ID, a tag or a ref into a concrete Pin.
	ResolveVersion(ctx context.Context, packageName, version string) (common.Pin, error)

	// RegisterInstance makes the package instance available for clients.
	//
	// It uploads the instance to the storage, waits until the storage verifies
	// its hash matches instance ID in 'pin', and then registers the package in
	// the repository, making it discoverable.
	//
	// 'pin' here should match the package body, otherwise CIPD backend will
	// reject the package. Either get it from builder.BuildInstance (when building
	// a new package) or from reader.CalculatePin (when uploading an existing
	// package file).
	//
	// 'timeout' specifies for how long to wait until the instance hash is
	// verified by the storage backend. If 0, default CASFinalizationTimeout will
	// be used.
	RegisterInstance(ctx context.Context, pin common.Pin, src pkg.Source, attestation string, timeout time.Duration) error

	// DescribeInstance returns information about a package instance.
	//
	// May also be used as a simple instance presence check, if opts is nil. If
	// the request succeeds, then the instance exists.
	DescribeInstance(ctx context.Context, pin common.Pin, opts *DescribeInstanceOpts) (*InstanceDescription, error)

	// DescribeClient returns information about a CIPD client binary matching the
	// given client package pin.
	DescribeClient(ctx context.Context, pin common.Pin) (*ClientDescription, error)

	// SetRefWhenReady moves a ref to point to a package instance.
	SetRefWhenReady(ctx context.Context, ref string, pin common.Pin) error

	// AttachTagsWhenReady attaches tags to an instance.
	AttachTagsWhenReady(ctx context.Context, pin common.Pin, tags []string) error

	// AttachMetadataWhenReady attaches metadata to an instance.
	AttachMetadataWhenReady(ctx context.Context, pin common.Pin, md []Metadata) error

	// FetchPackageRefs returns information about all refs defined for a package.
	//
	// The returned list is sorted by modification timestamp (newest first).
	FetchPackageRefs(ctx context.Context, packageName string) ([]RefInfo, error)

	// FetchInstance downloads a package instance file from the repository.
	//
	// It verifies that the package hash matches pin.InstanceID.
	//
	// It returns a pkg.Source pointing to the raw package data. The caller must
	// close it when done.
	FetchInstance(ctx context.Context, pin common.Pin) (pkg.Source, error)

	// FetchInstanceTo downloads a package instance file into the given writer.
	//
	// This is roughly the same as getting a reader with 'FetchInstance' and
	// copying its data into the writer, except this call skips unnecessary temp
	// files if the client is not using cache.
	//
	// It verifies that the package hash matches pin.InstanceID, but does it while
	// writing to 'output', so expect to discard all data there if FetchInstanceTo
	// returns an error.
	FetchInstanceTo(ctx context.Context, pin common.Pin, output io.WriteSeeker) error

	// ListPackages returns a list packages and prefixes under the given prefix.
	ListPackages(ctx context.Context, prefix string, recursive, includeHidden bool) ([]string, error)

	// SearchInstances finds instances of some package with all given tags.
	//
	// Returns their concrete Pins. If the package doesn't exist at all, returns
	// empty slice and nil error.
	SearchInstances(ctx context.Context, packageName string, tags []string) (common.PinSlice, error)

	// ListInstances enumerates instances of a package, most recent first.
	//
	// Returns an object that can be used to fetch the listing, page by page.
	ListInstances(ctx context.Context, packageName string) (InstanceEnumerator, error)

	// FindDeployed returns a list of packages deployed to the site root.
	//
	// It just does a shallow examination of the metadata directory, without
	// paranoid checks that all installed packages are free from corruption.
	FindDeployed(ctx context.Context) (common.PinSliceBySubdir, error)

	// EnsurePackages installs, removes and updates packages in the site root.
	//
	// Given a description of what packages (and versions) should be installed it
	// will do all necessary actions to bring the state of the site root to the
	// desired one.
	//
	// If the update was only partially applied, returns both Actions and error.
	//
	// NOTE: You can repair the current deployment by passing in the output of
	// FindDeployed, plus an opts.Paranoia. Doing this with opts.DryRun=true
	// will check the integrity of the current deployment.
	EnsurePackages(ctx context.Context, pkgs common.PinSliceBySubdir, opts *EnsureOptions) (ActionMap, error)
}

// EnsureOptions is passed to Client.EnsurePackages.
//
// This can be used to control HOW Ensure does its actions.
type EnsureOptions struct {
	// Paranoia controls how much verification EnsurePackages does to verify that
	// the currently-installed packages are, in fact, correctly installed.
	//
	// If EnsurePackages determines that packages are NOT correctly installed, it
	// will attempt to fix them.
	//
	// Defaults to NotParanoid.
	// See the enum for more info.
	Paranoia ParanoidMode

	// DryRun, if true, will only check for changes and return them in the
	// ActionMap, but won't actually perform them.
	DryRun bool

	// Silent, if true, suppresses all logging output from EnsurePackages.
	Silent bool

	// OverrideInstallMode, if set, will be the install mode used for all
	// packages installed or repaired by this ensure operation. Note that
	// Paranoia needs to be at least CheckDeployed to change the install
	// mode of an already-deployed package.
	OverrideInstallMode pkg.InstallMode
}

// ClientOptions is passed to NewClient and NewClientFromEnv.
//
// If you construct options manually to call NewClient, you almost certainly
// also need to call LoadFromEnv to load unset values from the process
// environment and the config file before passing options to NewClient.
// NewClientFromEnv will do that for you.
type ClientOptions struct {
	// ServiceURL is root URL of the backend service.
	ServiceURL string

	// Root is a site root directory.
	//
	// It is a directory where packages will be installed to. It also hosts
	// .cipd/* directory that tracks internal state of installed packages and
	// keeps various cache files. 'Root' can be an empty string if the client is
	// not going to be used to deploy or remove local packages.
	Root string

	// CacheDir is a directory for shared cache.
	//
	// If empty, instances are not cached and tags are cached inside the site
	// root. If both Root and CacheDir are empty, tag cache is disabled.
	CacheDir string

	// ReadOnlyCacheDir is a directory for a read-only shared cache prepared with
	// `cipd cache-prepare`.
	//
	// If set, tags, refs and instances are used from this cache before CacheDir.
	ReadOnlyCacheDir string

	// Versions is optional database of (pkg, version) => instance ID resolutions.
	//
	// If set, it will be used for all version resolutions done by the client.
	// The client won't be consulting (or updating) the tag cache and won't make
	// 'ResolveVersion' backend RPCs.
	//
	// This is primarily used to implement $ResolvedVersions ensure file feature.
	Versions ensure.VersionsFile

	// AnonymousClient is http.Client that doesn't attach authentication headers.
	//
	// Will be used when talking to the Google Storage. We use signed URLs that do
	// not require additional authentication.
	//
	// Default is http.DefaultClient.
	AnonymousClient *http.Client

	// AuthenticatedClient is http.Client that attaches authentication headers.
	//
	// Will be used when talking to the backend. Callers that populate this field
	// directly are responsible for configuring host restrictions (e.g. via
	// [auth.Options.RestrictToHosts] or [ModifyAuthOpts]) if ServiceURL may come
	// from untrusted input such as an ensure file.
	//
	// Default is same as AnonymousClient (it will probably not work for most
	// packages, since the backend won't authorize an anonymous access).
	AuthenticatedClient *http.Client

	// MaxThreads defines how many threads to use when unzipping packages.
	//
	// If 0 or negative, will use all available CPUs.
	MaxThreads int

	// ParallelDownloads defines how many packages are allowed to be fetched
	// concurrently.
	//
	// Possible values:
	//   0: will use some default value (perhaps loading it from the environ).
	//  <0: will do fetching and unzipping completely serially.
	//   1: will fetch at most one package at once and unzip in parallel to that.
	//  >1: will fetch multiple packages at once and unzip in parallel to that.
	ParallelDownloads int

	// UserAgent is put into User-Agent HTTP header with each request.
	//
	// Default is UserAgent const.
	UserAgent string

	// LoginInstructions is appended to "permission denied" error messages.
	LoginInstructions string

	// PluginsContext is a context to use for logging from plugins (if any).
	//
	// If not set, logging from plugins will be ignored.
	PluginsContext context.Context

	// AdmissionPlugin is the deployment admission plugin command line (if any).
	//
	// Will be started lazily when needed.
	AdmissionPlugin []string

	// ProxyURL is an URL of a local HTTP server to use for backend calls.
	//
	// This should be a regular clear text (not TLS) HTTP 1.1 or 2.0 server that
	// exposes the same RPCs as the standard remote CIPD backend. This is **not**
	// a generic HTTP proxy (i.e. CIPD client won't be sending CONNECT requests to
	// it).
	//
	// The client will be sending all HTTP requests in a regular way, just into
	// the proxy's port. It will keep `Host` header set to the original target of
	// the request (to let the proxy know what CIPD backend service is being
	// used).
	//
	// The primary purpose is to allow running the CIPD client in an environment
	// where there's no direct network connectivity with the CIPD backend and
	// the Google Storage.
	//
	// All calls to the proxy will be done without any credentials (since
	// refreshing access tokens requires network connectivity to the OAuth
	// backend). It is assumed the proxy has its own credentials it uses to
	// communicate with the remote CIPD backend and that access to the proxy
	// endpoint is secured via some other means (e.g. unix filesystem permissions,
	// firewall rules, etc.) so that unauthorized processes can't take advantage
	// of the proxy's credentials.
	//
	// When using a proxy, AnonymousClient and AuthenticatedClient are ignored
	// (a custom private HTTP client is used instead).
	//
	// Currently only `unix://<abs path>` URLs are supported (to communicate with
	// a proxy over a Unix domain socket at the given path).
	ProxyURL string

	// If true, this disables ALL network communication for the client,
	// overriding AnonymousClient, AuthenticatedClient and ProxyURL.
	DisableNetwork bool

	// Mocks used by tests.
	casMock          casgrpcpb.StorageClient
	repoMock         repogrpcpb.RepositoryClient
	storageMock      storage
	mockedConfigFile string
}

// Normalize validates and normalizes the ClientOptions.
//
// This is called implicitly by [NewClient].
func (opts *ClientOptions) Normalize() error {
	if opts.AnonymousClient == nil {
		opts.AnonymousClient = http.DefaultClient
	}
	if opts.AuthenticatedClient == nil {
		opts.AuthenticatedClient = opts.AnonymousClient
	}
	if opts.UserAgent == "" {
		opts.UserAgent = UserAgent
	}
	if opts.MaxThreads <= 0 {
		opts.MaxThreads = runtime.NumCPU()
	}
	if opts.ParallelDownloads == 0 {
		opts.ParallelDownloads = DefaultParallelDownloads
	}

	// Ensure all of our paths are absolute.
	toAbs := []struct {
		name string
		path *string
	}{
		{"Root", &opts.Root},
		{"CacheDir", &opts.CacheDir},
		{"ReadOnlyCacheDir", &opts.ReadOnlyCacheDir},
	}
	for _, entry := range toAbs {
		if *entry.path != "" {
			var err error
			*entry.path, err = filepath.Abs(*entry.path)
			if err != nil {
				return cipderr.BadArgument.Apply(
					errors.Fmt("Converting %s (%q) to absolute: %w", entry.name, *entry.path, err))
			}
		}
	}

	if opts.ReadOnlyCacheDir != "" && opts.ReadOnlyCacheDir == opts.CacheDir {
		return cipderr.BadArgument.Apply(errors.Fmt("ReadOnlyCacheDir and CacheDir are the same: %q", opts.CacheDir))
	}

	// Validate and normalize service URL.
	if opts.ServiceURL == "" {
		return cipderr.BadArgument.Apply(errors.New("ServiceURL is required"))
	}
	parsed, err := url.Parse(opts.ServiceURL)
	if err != nil {
		return cipderr.BadArgument.Apply(errors.Fmt("not a valid URL %q: %w", opts.ServiceURL, err))
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return cipderr.BadArgument.Apply(errors.Fmt("expecting a root URL, not %q", opts.ServiceURL))
	}
	opts.ServiceURL = fmt.Sprintf("%s://%s", parsed.Scheme, parsed.Host)

	if !opts.DisableNetwork && opts.ProxyURL != "" {
		opts.LoginInstructions = "check the CIPD proxy configuration"
	}

	return nil
}

// LoadFromEnv loads supplied default values from an environment into opts.
//
// Uses the environment in the context via luci/common/system/environ library,
// falling back to the regular process environment as usual (so if you don't
// need to mess with the process environment, just pass any context, it would
// work fine).
//
// Loads and interprets the configuration file based on `CIPD_CONFIG_FILE` env
// var (defaulting to `/etc/chrome-infra/cipd.cfg` on Linux/OSX and
// `C:\chrome-infra\cipd.cfg` on Windows). See configpb/config.proto for the
// schema.
func (opts *ClientOptions) LoadFromEnv(ctx context.Context) error {
	env := environ.FromCtx(ctx)

	if opts.CacheDir == "" {
		if v := env.Get(EnvCacheDir); v != "" {
			if !filepath.IsAbs(v) {
				return cipderr.BadArgument.Apply(errors.Fmt("bad %s %q: not an absolute path", EnvCacheDir, v))
			}
			opts.CacheDir = v
		}
	}
	if opts.ReadOnlyCacheDir == "" {
		if v := env.Get(EnvReadOnlyCacheDir); v != "" {
			if !filepath.IsAbs(v) {
				return cipderr.BadArgument.Apply(errors.Fmt("bad %s %q: not an absolute path", EnvReadOnlyCacheDir, v))
			}
			opts.ReadOnlyCacheDir = v
		}
	}
	if opts.MaxThreads == 0 {
		if v := env.Get(EnvMaxThreads); v != "" {
			maxThreads, err := strconv.Atoi(v)
			if err != nil {
				return cipderr.BadArgument.Apply(errors.Fmt("bad %s %q: not an integer", EnvMaxThreads, v))
			}
			opts.MaxThreads = maxThreads
		}
	}
	if opts.ParallelDownloads == 0 {
		if v := env.Get(EnvParallelDownloads); v != "" {
			val, err := strconv.Atoi(v)
			if err != nil {
				return cipderr.BadArgument.Apply(errors.Fmt("bad %s %q: not an integer", EnvParallelDownloads, v))
			}
			// CIPD_PARALLEL_DOWNLOADS == 0 means "no parallel work at all", this is
			// conveyed by negatives in opts.ParallelDownloads (because 0 was already
			// used to represent "use defaults").
			if val == 0 {
				opts.ParallelDownloads = -1
			} else {
				opts.ParallelDownloads = val
			}
		} else {
			opts.ParallelDownloads = DefaultParallelDownloads
		}
	}
	if opts.UserAgent == "" {
		if v := env.Get(EnvHTTPUserAgentPrefix); v != "" {
			opts.UserAgent = fmt.Sprintf("%s/%s", v, UserAgent)
		}
	}
	if len(opts.AdmissionPlugin) == 0 {
		if v := env.Get(EnvAdmissionPlugin); v != "" {
			if err := json.Unmarshal([]byte(v), &opts.AdmissionPlugin); err != nil {
				return cipderr.BadArgument.Apply(errors.Fmt("bad %s %q: not a valid JSON", EnvAdmissionPlugin, v))
			}
		}
	}

	// These are validated in NewClient.
	if v := env.Get(EnvCIPDServiceURL); v != "" {
		opts.ServiceURL = v
	}
	if v := env.Get(EnvCIPDProxyURL); v != "" {
		opts.ProxyURL = v
	}
	if v := env.Get(EnvCIPDDisableNetwork); v == "true" || v == "1" {
		opts.DisableNetwork = true
	}

	// Load the config from CIPD_CONFIG_FILE if given, falling back to some
	// default path. When loading based on the env var, the config file *must* be
	// present. If CIPD_CONFIG_FILE is `-`, just skip loading any configs.
	configPath := ""
	allowMissing := false // if true, don't fail if configPath is missing
	switch pathFromEnv := env.Get(EnvConfigFile); {
	case pathFromEnv == "-":
		// just skip setting configPath
	case pathFromEnv != "":
		configPath = filepath.Clean(pathFromEnv)
		if !filepath.IsAbs(configPath) {
			return cipderr.BadArgument.Apply(errors.Fmt("bad %s %q: must be an absolute path", EnvConfigFile, pathFromEnv))
		}
	default:
		configPath = DefaultConfigFilePath()
		if opts.mockedConfigFile != "" {
			configPath = opts.mockedConfigFile
		}
		allowMissing = true
	}

	if configPath != "" {
		cfg, err := loadConfigFile(configPath)
		if err != nil {
			if !os.IsNotExist(err) || !allowMissing {
				return cipderr.BadArgument.Apply(errors.Fmt("loading CIPD config: %w", err))
			}
			cfg = &configpb.ClientConfig{}
		} else {
			logging.Debugf(ctx, "Loaded CIPD config from %q", configPath)
		}
		// Pick up the admission plugin from the config only if there's none
		// defined in the environment.
		if len(opts.AdmissionPlugin) == 0 {
			if cfg.GetPlugins().GetAdmission().GetCmd() != "" {
				opts.AdmissionPlugin = append([]string{cfg.Plugins.Admission.Cmd}, cfg.Plugins.Admission.Args...)
			}
		}
	}

	return nil
}

// DefaultConfigFilePath is path to the config to load by default.
func DefaultConfigFilePath() string {
	if runtime.GOOS == "windows" {
		return "C:\\chrome-infra\\cipd.cfg"
	}
	return "/etc/chrome-infra/cipd.cfg"
}

// loadConfigFile reads and parses the configuration file.
func loadConfigFile(path string) (*configpb.ClientConfig, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Allow unknown fields, since we don't know what future changes to the config
	// file will happen and we'll need to keep compatibility with older client
	// versions.
	opts := prototext.UnmarshalOptions{
		DiscardUnknown: true,
	}
	cfg := &configpb.ClientConfig{}
	if err := opts.Unmarshal(blob, cfg); err != nil {
		return nil, errors.Fmt("can't unmarshal text proto at %s: %w", path, err)
	}

	return cfg, nil
}

// initPluginHost creates a new plugin.Host.
//
// It is implemented in a separate client_plugin_host.go, allowing to statically
// turn off the plugin system via build tags.
var initPluginHost func(ctx context.Context) plugin.Host

// NewClientFromEnv initializes CIPD client using given options and
// applying settings from the environment and the configuration file on top
// using ClientOptions' LoadFromEnv.
//
// This is the preferred method of constructing fully-functioning CIPD clients
// programmatically.
//
// If the client will be used to install packages, at least Root in
// ClientOptions must be populated (otherwise EnsurePackages will fail). If the
// client will be used only to make backend calls (e.g. to resolve versions),
// Root can be empty.
//
// If AuthenticatedClient in ClientOptions is unset, initializes a new
// authenticating client if necessary using the hardcoded Chrome Infra OAuth
// client credentials.
//
// The CIPD client will use the given context for logging from plugins (if any).
//
// The client must be shutdown with Close when no longer needed.
func NewClientFromEnv(ctx context.Context, opts ClientOptions) (Client, error) {
	if err := opts.LoadFromEnv(ctx); err != nil {
		return nil, err
	}
	if !opts.DisableNetwork && opts.AuthenticatedClient == nil {
		// When using a proxy, the proxy does authenticated requests to the backend
		// and the client just hits it anonymously (see ClientOptions.ProxyURL).
		if opts.ProxyURL != "" {
			logging.Debugf(ctx, "Detected %q, skipping authentication", EnvCIPDProxyURL)
		} else {
			authOpts := ModifyAuthOpts(chromeinfra.DefaultAuthOptions())
			client, err := auth.NewAuthenticator(ctx, auth.OptionalLogin, authOpts).Client()
			if err != nil {
				return nil, cipderr.Auth.Apply(errors.Fmt("initializing auth client: %w", err))
			}
			opts.AuthenticatedClient = client
			opts.LoginInstructions = "run `cipd auth-login` to login or relogin"
		}
	}
	if opts.ServiceURL == "" {
		opts.ServiceURL = chromeinfra.CIPDServiceURL
	}
	if opts.PluginsContext == nil {
		opts.PluginsContext = ctx
	}
	return NewClient(opts)
}

// NewClient initializes CIPD client using given options.
//
// This is a relatively low level function that doesn't lookup any environment
// variables or configuration files to populate unset fields in ClientOptions
// and doesn't hardcode any preferences.
//
// If you just need to construct a simple functioning CIPD client with all
// defaults based on the environment, use NewClientFromEnv. If you need to
// examine options before constructing the client, use ClientOption's
// LoadFromEnv before calling NewClient.
//
// The client must be shutdown with Close when no longer needed.
func NewClient(opts ClientOptions) (Client, error) {
	if err := opts.Normalize(); err != nil {
		return nil, err
	}

	parsed, err := url.Parse(opts.ServiceURL)
	if err != nil {
		panic(errors.Fmt("impossible: opts.ServiceURL (%q) invalid: %s", opts.ServiceURL, err))
	}

	// Setup an http.Client to talk to the proxy. We can't use the default one
	// since it doesn't work over domain sockets. We also always want to connect
	// to the proxy regardless of the target of the call.
	anonClient := opts.AnonymousClient
	authClient := opts.AuthenticatedClient
	prpcInsecure := parsed.Scheme == "http" // for testing with local dev server
	var proxyTransportClose func() error
	if !opts.DisableNetwork && opts.ProxyURL != "" {
		proxyTransport, err := proxyclient.NewProxyTransport(opts.ProxyURL)
		if err != nil {
			return nil, cipderr.BadArgument.Apply(errors.Fmt("bad %s %q: %w", EnvCIPDProxyURL, opts.ProxyURL, err))
		}
		anonClient = &http.Client{Transport: proxyTransport.RoundTripper}
		authClient = anonClient
		prpcInsecure = true // no TLS when talking to the proxy
		proxyTransportClose = proxyTransport.Close
	}

	var mkConn func(service string) grpc.ClientConnInterface
	if opts.DisableNetwork {
		mkConn = func(service string) grpc.ClientConnInterface {
			return devNullConn(service)
		}
	} else {
		prpcC := &prpc.Client{
			C:    authClient,
			Host: parsed.Host,
			Options: &prpc.Options{
				UserAgent: opts.UserAgent,
				Insecure:  prpcInsecure,
				Retry: func() retry.Iterator {
					return &retry.ExponentialBackoff{
						Limited: retry.Limited{
							Delay:   time.Second,
							Retries: 10,
						},
					}
				},
			},
		}
		mkConn = func(service string) grpc.ClientConnInterface {
			return prpcC
		}
	}

	cas := opts.casMock
	if cas == nil {
		cas = casgrpcpb.NewStorageClient(mkConn("cipd.Storage"))
	}
	repo := opts.repoMock
	if repo == nil {
		repo = repogrpcpb.NewRepositoryClient(mkConn("cipd.Repository"))
	}
	s := opts.storageMock
	if s == nil {
		if opts.DisableNetwork {
			s = storageDevNull{}
		} else {
			s = &storageImpl{
				chunkSize: uploadChunkSize,
				userAgent: opts.UserAgent,
				client:    anonClient,
			}
		}
	}

	var pluginHost plugin.Host
	if len(opts.AdmissionPlugin) != 0 {
		ctx := opts.PluginsContext
		if ctx == nil {
			return nil, errors.New("a plugins context is required when using plugins")
		}
		if initPluginHost != nil {
			pluginHost = initPluginHost(ctx)
		}
		if pluginHost != nil {
			err := pluginHost.Initialize(plugin.Config{
				ServiceURL: opts.ServiceURL,
				Repository: repo,
			})
			if err != nil {
				return nil, errors.Fmt("initializing the plugin host: %w", err)
			}
		} else {
			logging.Warningf(ctx, "CIPD plugins are disabled, but an admission plugin is requested")
		}
	}

	client := &clientImpl{
		ClientOptions:       opts,
		cas:                 cas,
		repo:                repo,
		storage:             s,
		deployer:            deployer.New(opts.Root),
		proxyTransportClose: proxyTransportClose,
		pluginHost:          pluginHost,
		clientLaunchTime:    time.Now(),
	}

	// Initialize version cache.
	if opts.CacheDir != "" || opts.Root != "" {
		client.versionCache = &internal.VersionCache{
			FS: fs.NewFileSystem(cmp.Or(
				opts.CacheDir,
				filepath.Join(opts.Root, fs.SiteServiceDir),
			), ""),
			SaveName: internal.UseLegacyVCName,
			Refs:     internal.Passthrough,
		}
	}

	if opts.ReadOnlyCacheDir != "" {
		roCache := &internal.VersionCache{
			FS:             fs.NewFileSystem(opts.ReadOnlyCacheDir, ""),
			Tags:           internal.DisableWrite,
			FileObjectRefs: internal.DisableWrite,
			Refs:           internal.DisableWrite,
		}
		if client.versionCache != nil {
			client.versionCache.ChainTo = roCache
		} else {
			client.versionCache = roCache
		}
	}

	if len(opts.AdmissionPlugin) != 0 && client.pluginHost != nil {
		client.pluginAdmission, err = client.pluginHost.NewAdmissionPlugin(opts.AdmissionPlugin)
		if err != nil {
			return nil, errors.Fmt("initializing the admission plugin: %w", err)
		}
	}

	return client, nil
}

// MaybeUpdateClient will update the client binary at clientExe (given as
// a native path) to targetVersion if it's out of date (based on its hash).
//
// This update is done from the "infra/tools/cipd/${platform}" package, see
// ClientPackage. The function will use the given ClientOptions to figure out
// how to establish a connection with the backend. Its Root and CacheDir values
// are ignored (values derived from clientExe are used instead).
//
// If given 'digests' is not nil, will make sure the hash of the downloaded
// client binary is in 'digests'.
//
// Note that this function make sense only in a context of a default CIPD CLI
// client. Other binaries that link to cipd package should not use it, they'll
// be "updated" to the CIPD client binary.
func MaybeUpdateClient(ctx context.Context, opts ClientOptions, targetVersion, clientExe string, digests *digests.ClientDigestsFile) (common.Pin, error) {
	if err := common.ValidateInstanceVersion(targetVersion); err != nil {
		return common.Pin{}, err
	}

	opts.Root = filepath.Dir(clientExe)
	opts.CacheDir = filepath.Join(opts.Root, ".cipd_client_cache")

	client, err := NewClient(opts)
	if err != nil {
		return common.Pin{}, err
	}
	defer client.Close(ctx)

	impl := client.(*clientImpl)

	fs := fs.NewFileSystem(opts.Root, filepath.Join(opts.CacheDir, "trash"))
	defer fs.CleanupTrash(ctx)

	pin, err := impl.maybeUpdateClient(ctx, fs, targetVersion, clientExe, digests)
	if err == nil {
		impl.ensureClientVersionInfo(ctx, fs, pin, clientExe)
	}
	return pin, err
}

type clientImpl struct {
	ClientOptions

	// pRPC API clients.
	cas  casgrpcpb.StorageClient
	repo repogrpcpb.RepositoryClient

	// batchLock protects guts of by BeginBatch/EndBatch implementation.
	batchLock    sync.Mutex
	batchNesting int
	batchPending map[batchAwareOp]struct{}

	// storage knows how to upload and download raw binaries using signed URLs.
	storage storage
	// deployer knows how to install packages to local file system. Thread safe.
	deployer deployer.Deployer
	// proxyTransportClose is used to close the CIPD proxy connection, if any.
	proxyTransportClose func() error

	// versionCache is a file-system based cache of resolved tags.
	versionCache *internal.VersionCache

	// clientLaunchTime is the time at which this client was created with
	// [NewClient], and is used to set [internal.InstanceCache].GCLaunchTime.
	clientLaunchTime time.Time

	// Plugin system.
	pluginHost      plugin.Host            // nil if disabled
	pluginAdmission plugin.AdmissionPlugin // nil if disabled
}

type batchAwareOp int

const (
	batchAwareOpSaveVersionCache batchAwareOp = iota
	batchAwareOpCleanupTrash
	batchAwareOpClearAdmissionCache
)

// See https://golang.org/ref/spec#Method_expressions
var batchAwareOps = map[batchAwareOp]func(*clientImpl, context.Context){
	batchAwareOpSaveVersionCache:    (*clientImpl).saveVersionCache,
	batchAwareOpCleanupTrash:        (*clientImpl).cleanupTrash,
	batchAwareOpClearAdmissionCache: (*clientImpl).clearAdmissionCache,
}

func (c *clientImpl) saveVersionCache(ctx context.Context) {
	if c.versionCache != nil {
		if err := c.versionCache.Flush(ctx); err != nil {
			logging.Warningf(ctx, "Failed to save tag cache: %s", err)
		}
	}
}

func (c *clientImpl) cleanupTrash(ctx context.Context) {
	if f := c.deployer.FS(); f != nil {
		f.EnsureDirectoryGone(ctx, filepath.Join(f.Root(), fs.SiteServiceDir, "tmp"))
		f.CleanupTrash(ctx)
	}
}

func (c *clientImpl) clearAdmissionCache(ctx context.Context) {
	if c.pluginAdmission != nil {
		c.pluginAdmission.ClearCache()
	}
}

// instanceCache returns a managed instance cache to download packages into.
//
// Returns a new object each time. Multiple InstanceCache objects may perhaps
// share the same underlying cache directory if used concurrently (just like
// two different CIPD processes share it).
//
// This is a heavy object that may spawn multiple goroutines inside. Must be
// closed with Close() when done working with it.
//
// NOTE: This is intentionally not producing a single cache which lives for
// the life of the client:
//   - The ManagedInstanceCache RequestInstances/WaitInstance are 'paired'.
//     Returning the same cache for multiple calls into the client (e.g.
//     parallel EnsurePackages calls) would result in the two calls
//     inadvertently seeing each other's requests/responses.
//   - InstanceCaches with `Tmp = true` would race with each other if multiple
//     goroutines asked them to fetch the same instance, because in temp mode,
//     each instance file self-destructs on close.
//
// Both of these are fixable with effort, but on the balance it's not worth it;
// 99.9% of cipd Client usages will call e.g. EnsurePackages once and discard
// the client. The main reason to share an instance cache is to coordinate the
// garbage collection processes so multiple processes don't stomp on each
// other. We use `InstanceCache.GCLaunchTime = c.clientLaunchTime` as a
// mitigation for this.
func (c *clientImpl) instanceCache(ctx context.Context) (*internal.ManagedInstanceCache, error) {
	caches := make([]*internal.InstanceCache, 0, 2)
	if c.ReadOnlyCacheDir != "" {
		caches = append(caches, &internal.InstanceCache{
			FS:                 fs.NewFileSystem(filepath.Join(c.ReadOnlyCacheDir, instancesSubdir), ""),
			PassiveWritePolicy: internal.DisablePassiveWrites,
		})
	}

	if c.CacheDir != "" {
		// This is a persistent global cache.
		caches = append(caches, &internal.InstanceCache{
			FS:           fs.NewFileSystem(filepath.Join(c.CacheDir, instancesSubdir), ""),
			Fetcher:      c.remoteFetchInstance,
			GCLaunchTime: c.clientLaunchTime,
		})
	} else {
		// This is going to be a temporary cache that self-destructs.

		// By default tmpDir is blank, which will make MkdirTemp use the system's
		// /tmp as the root, and cipd_dl_XXXXXX as the temp dir template.
		var tmpDir string
		tmpPrefix := "cipd_dl_"
		if c.Root != "" {
			// But, if we have a root dir (e.g. `cipd xxx -root dir ...`), we can put
			// the temp cache inside that. It's still important to pick a tempdir
			// under this prefix so that multiple cipd processes all using the same
			// root (for whatever reason) will not create overlapping temporary
			// instance caches. If they did, they would interfere because temporary
			// instance cache entries self-destruct on close, and the entire cache
			// will be deleted when the cache closes.
			var err error
			// Create the root tmp directory in the site root guts.
			tmpDir, err = c.deployer.FS().EnsureDirectory(ctx, filepath.Join(c.Root, fs.SiteServiceDir, "tmp"))
			if err != nil {
				return nil, cipderr.IO.Apply(errors.Fmt("creating site root temp dir: %w", err))
			}
			// We don't need the `cipd_` because this root directory is already
			// clearly cipd related.
			tmpPrefix = "dl_"
		}
		cacheDir, err := os.MkdirTemp(tmpDir, tmpPrefix)
		if err != nil {
			return nil, cipderr.IO.Apply(errors.Fmt("creating temp instance cache dir: %w", err))
		}

		caches = append(caches, &internal.InstanceCache{
			FS:      fs.NewFileSystem(cacheDir, ""),
			Fetcher: c.remoteFetchInstance,
			Tmp:     true,
		})
	}

	return &internal.ManagedInstanceCache{
		Caches:            caches,
		ParallelDownloads: max(0, c.Options().ParallelDownloads),
	}, nil
}

func (c *clientImpl) Options() ClientOptions {
	return c.ClientOptions
}

func (c *clientImpl) Close(ctx context.Context) {
	if c.pluginAdmission != nil {
		c.pluginAdmission.Close(ctx)
	}
	if c.pluginHost != nil {
		c.pluginHost.Close(ctx)
	}
	if c.proxyTransportClose != nil {
		if err := c.proxyTransportClose(); err != nil {
			logging.Warningf(ctx, "Error closing the proxy transport: %s", err)
		}
	}
}

func (c *clientImpl) BeginBatch(ctx context.Context) {
	c.batchLock.Lock()
	defer c.batchLock.Unlock()
	c.batchNesting++
}

func (c *clientImpl) EndBatch(ctx context.Context) {
	c.batchLock.Lock()
	defer c.batchLock.Unlock()
	if c.batchNesting <= 0 {
		panic("EndBatch was called without a corresponding BeginBatch")
	}
	if c.batchNesting--; c.batchNesting == 0 {
		for op := range c.batchPending {
			batchAwareOps[op](c, ctx)
		}
		c.batchPending = nil
	}
}

func (c *clientImpl) doBatchAwareOp(ctx context.Context, op batchAwareOp) {
	c.batchLock.Lock()
	defer c.batchLock.Unlock()
	if c.batchNesting == 0 {
		// Not inside a batch, execute right now.
		batchAwareOps[op](c, ctx)
	} else {
		// Schedule to execute when 'EndBatch' is called.
		if c.batchPending == nil {
			c.batchPending = make(map[batchAwareOp]struct{}, 1)
		}
		c.batchPending[op] = struct{}{}
	}
}

func (c *clientImpl) FetchACL(ctx context.Context, prefix string) (acls []PackageACL, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: prefix,
		})
	}()

	if _, err := common.ValidatePackagePrefix(prefix); err != nil {
		return nil, err
	}

	resp, err := c.repo.GetInheritedPrefixMetadata(ctx, &repopb.PrefixRequest{
		Prefix: prefix,
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	return prefixMetadataToACLs(resp), nil
}

func (c *clientImpl) ModifyACL(ctx context.Context, prefix string, changes []PackageACLChange) (err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: prefix,
		})
	}()

	if _, err := common.ValidatePackagePrefix(prefix); err != nil {
		return err
	}

	// Fetch existing metadata, if any.
	meta, err := c.repo.GetPrefixMetadata(ctx, &repopb.PrefixRequest{
		Prefix: prefix,
	}, expectedCodes)
	if code := status.Code(err); code != codes.OK && code != codes.NotFound {
		return c.rpcErr(err, nil)
	}

	// Construct new empty metadata for codes.NotFound.
	if meta == nil {
		meta = &repopb.PrefixMetadata{Prefix: prefix}
	}

	// Apply mutations.
	if dirty, err := mutateACLs(meta, changes); !dirty || err != nil {
		return err
	}

	// Store the new metadata. This call will check meta.Fingerprint.
	_, err = c.repo.UpdatePrefixMetadata(ctx, meta, expectedCodes)
	return c.rpcErr(err, nil)
}

func (c *clientImpl) FetchRoles(ctx context.Context, prefix string) (roles []string, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: prefix,
		})
	}()

	if _, err := common.ValidatePackagePrefix(prefix); err != nil {
		return nil, err
	}

	resp, err := c.repo.GetRolesInPrefix(ctx, &repopb.PrefixRequest{
		Prefix: prefix,
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	out := make([]string, len(resp.Roles))
	for i, r := range resp.Roles {
		out[i] = r.Role.String()
	}
	return out, nil
}

func (c *clientImpl) FetchRolesOnBehalfOf(ctx context.Context, prefix string, id identity.Identity) (roles []string, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: prefix,
		})
	}()

	if _, err := common.ValidatePackagePrefix(prefix); err != nil {
		return nil, err
	}

	if err := id.Validate(); err != nil {
		return nil, err
	}

	resp, err := c.repo.GetRolesInPrefixOnBehalfOf(ctx, &repopb.PrefixRequestOnBehalfOf{
		PrefixRequest: &repopb.PrefixRequest{Prefix: prefix},
		Identity:      string(id),
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	out := make([]string, len(resp.Roles))
	for i, r := range resp.Roles {
		out[i] = r.Role.String()
	}
	return out, nil
}

func (c *clientImpl) FetchPermissions(ctx context.Context, prefix string) (perms *PrefixPermissions, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: prefix,
		})
	}()

	if _, err := common.ValidatePackagePrefix(prefix); err != nil {
		return nil, err
	}

	resp, err := c.repo.GetPermissions(ctx, &repopb.PrefixRequest{
		Prefix: prefix,
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	return permissionsFromProto(resp), nil
}

func (c *clientImpl) ListPackages(ctx context.Context, prefix string, recursive, includeHidden bool) (list []string, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: prefix,
		})
	}()

	if _, err := common.ValidatePackagePrefix(prefix); err != nil {
		return nil, err
	}

	resp, err := c.repo.ListPrefix(ctx, &repopb.ListPrefixRequest{
		Prefix:        prefix,
		Recursive:     recursive,
		IncludeHidden: includeHidden,
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	listing := resp.Packages
	for _, pfx := range resp.Prefixes {
		listing = append(listing, pfx+"/")
	}
	sort.Strings(listing)
	return listing, nil
}

func (c *clientImpl) ResolveVersion(ctx context.Context, packageName, version string) (pin common.Pin, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: packageName,
			Version: version,
		})
	}()

	if err := common.ValidatePackageName(packageName); err != nil {
		return common.Pin{}, err
	}

	// Is it instance ID already? Then it is already resolved.
	if common.ValidateInstanceID(version, common.AnyHash) == nil {
		return common.Pin{PackageName: packageName, InstanceID: version}, nil
	}
	if err := common.ValidateInstanceVersion(version); err != nil {
		return common.Pin{}, err
	}

	// Use the preresolved version if configured to do so. Do NOT fallback to
	// the backend calls. A missing version is an error.
	if c.Versions != nil {
		return c.Versions.ResolveVersion(packageName, version)
	}

	// cacheResolver will be nil, VersionCache.ResolveTag or
	// VersionCache.ResolveRef.
	//
	// cacheAdder will be nil, VersionCache.AddTag or VersionCache.AddRef.
	var cacheResolver func(ctx context.Context, serviceURL, pkg string, vers string) (common.Pin, error)
	var cacheAdder func(ctx context.Context, serviceURL string, pin common.Pin, vers string) error

	// Use a local cache when resolving tags to avoid round trips to the backend
	// when calling same 'cipd ensure' command again and again.
	if common.ValidateInstanceTag(version) == nil {
		if cache := c.versionCache; cache != nil {
			cacheResolver = cache.ResolveTag
			cacheAdder = cache.AddTag
		}
	} else if common.ValidatePackageRef(version) == nil {
		if cache := c.versionCache; cache != nil {
			cacheResolver = cache.ResolveRef
			cacheAdder = cache.AddRef
		}
	}
	if cacheResolver != nil {
		cached, err := cacheResolver(ctx, c.ServiceURL, packageName, version)
		if err != nil {
			logging.Warningf(ctx, "Could not query version cache for %q@%q: %s", packageName, version, err)
		}
		if cached.InstanceID != "" {
			logging.Debugf(ctx, "Version cache hit for %s@%s - %s", packageName, version, cached.InstanceID)
			return cached, nil
		}
	}

	// Cache wasn't useful, try the backend.
	resp, err := c.repo.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
		Package: packageName,
		Version: version,
	}, expectedCodes)
	if err != nil {
		return common.Pin{}, c.rpcErr(err, map[codes.Code]cipderr.Code{
			// May happen when using an ambiguous tag. Consider it a bad version too.
			codes.FailedPrecondition: cipderr.InvalidVersion,
		})
	}
	pin = common.Pin{
		PackageName: packageName,
		InstanceID:  common.ObjectRefToInstanceID(resp.Instance),
	}

	if cacheAdder != nil {
		if err := cacheAdder(ctx, c.ServiceURL, pin, version); err != nil {
			logging.Warningf(ctx, "Could not add version %q@%q - %s to the cache: %s", packageName, version, pin.InstanceID, err)
		}
		c.doBatchAwareOp(ctx, batchAwareOpSaveVersionCache)
	}

	return pin, nil
}

// ensureClientVersionInfo is called only with the specially constructed client,
// see MaybeUpdateClient function.
func (c *clientImpl) ensureClientVersionInfo(ctx context.Context, fs fs.FileSystem, pin common.Pin, clientExe string) {
	expect, err := json.Marshal(version.Info{
		PackageName: pin.PackageName,
		InstanceID:  pin.InstanceID,
	})
	if err != nil {
		// Should never occur; only error could be if version.Info is not JSON
		// serializable.
		logging.WithError(err).Errorf(ctx, "Unable to generate version file content")
		return
	}

	verFile := version.GetVersionFile(clientExe)
	if data, err := os.ReadFile(verFile); err == nil && bytes.Equal(expect, data) {
		return // up to date
	}

	// There was an error reading the existing version file, or its content does
	// not match. Proceed with EnsureFile.
	err = fs.EnsureFile(ctx, verFile, func(of *os.File) error {
		_, err := of.Write(expect)
		return err
	})
	if err != nil {
		logging.WithError(err).Warningf(ctx, "Unable to update version info %q", verFile)
	}
}

// maybeUpdateClient is called only with the specially constructed client, see
// MaybeUpdateClient function.
func (c *clientImpl) maybeUpdateClient(ctx context.Context, fs fs.FileSystem,
	targetVersion, clientExe string, digests *digests.ClientDigestsFile) (common.Pin, error) {
	// currentHashMatches calculates the existing client binary hash and compares
	// it to 'obj'.
	currentHashMatches := func(obj *caspb.ObjectRef) (yep bool, err error) {
		hash, err := common.NewHash(obj.HashAlgo)
		if err != nil {
			return false, err
		}
		file, err := os.Open(clientExe)
		if err != nil {
			return false, err
		}
		defer file.Close()
		if _, err := io.Copy(hash, file); err != nil {
			return false, err
		}
		return common.HexDigest(hash) == obj.HexDigest, nil
	}

	c.BeginBatch(ctx)
	defer c.EndBatch(ctx)

	// Resolve the client version to a pin, to be able to later grab URL to the
	// binary by querying info for that pin.
	var pin common.Pin
	clientPackage, err := template.DefaultExpander().Expand(ClientPackage)
	if err != nil {
		return common.Pin{}, err // shouldn't be happening in reality
	}
	if pin, err = c.ResolveVersion(ctx, clientPackage, targetVersion); err != nil {
		return common.Pin{}, err
	}

	// The name of the client binary inside the client CIPD package. Acts only as
	// a key inside the extracted refs cache, nothing more, so can technically be
	// arbitrary.
	clientFileName := "cipd"
	if platform.CurrentOS() == "windows" {
		clientFileName = "cipd.exe"
	}

	// rememberClientRef populates the extracted refs cache.
	rememberClientRef := func(pin common.Pin, ref *caspb.ObjectRef) {
		if cache := c.versionCache; cache != nil {
			cache.AddExtractedObjectRef(ctx, c.ServiceURL, pin, clientFileName, ref)
			c.doBatchAwareOp(ctx, batchAwareOpSaveVersionCache)
		}
	}

	// Look up the hash corresponding to the pin in the extracted refs cache. See
	// rememberClientRef calls below for where it is stored initially. A cache
	// miss is fine, we'll reach to the backend to get the hash. A warm cache
	// allows skipping RPCs to the backend on a "happy path", when the client is
	// already up-to-date.
	var clientRef *caspb.ObjectRef
	if cache := c.versionCache; cache != nil {
		if clientRef, err = cache.ResolveExtractedObjectRef(ctx, c.ServiceURL, pin, clientFileName); err != nil {
			return common.Pin{}, err
		}
	}

	// If not using the tags cache or it is cold, ask the backend for an expected
	// client ref. Note that we do it even if we have 'digests' file available,
	// to handle the case when 'digests' file is stale (which can happen when
	// updating the client version file).
	var info *ClientDescription
	if clientRef == nil {
		if info, err = c.DescribeClient(ctx, pin); err != nil {
			return common.Pin{}, err
		}
		clientRef = info.Digest
	}

	// If using pinned client digests, make sure the hash reported by the backend
	// is mentioned there. In most cases a mismatch means the pinned digests file
	// is just stale. The mismatch can also happen if the backend is compromised
	// or the client package was forcefully replaced (this should never really
	// happen...).
	if digests != nil {
		plat := platform.CurrentPlatform()
		switch pinnedRef := digests.ClientRef(plat); {
		case pinnedRef == nil:
			return common.Pin{}, cipderr.InvalidVersion.Apply(errors.Fmt("there's no supported hash for %q in CIPD *.digests file", plat))
		case !digests.Contains(plat, clientRef):
			return common.Pin{},

				cipderr.Stale.Apply(errors.Fmt("the CIPD client hash reported by the backend (%s) is not in *.digests file, "+
					"if you changed CIPD client version recently most likely the *.digests "+
					"file is just stale and needs to be regenerated via 'cipd selfupdate-roll ...'",
					clientRef.HexDigest))
		default:
			clientRef = pinnedRef // pick the best supported hash algo from *.digests
		}
	}

	// Is the client binary already up-to-date (has the expected hash)?
	switch yep, err := currentHashMatches(clientRef); {
	case err != nil:
		return common.Pin{}, err // can't read clientExe
	case yep:
		// If we had to fetch the expected hash, store it in the cache to avoid
		// fetching it again. Don't do it if we read it from the cache initially (to
		// skip unnecessary cache write).
		if info != nil {
			rememberClientRef(pin, clientRef)
		}
		return pin, nil
	}

	if targetVersion == pin.InstanceID {
		logging.Infof(ctx, "Updating CIPD client to %s", pin)
	} else {
		logging.Infof(ctx, "Updating CIPD client to %s (%s)", pin, targetVersion)
	}

	// Grab the signed URL of the client binary if we haven't done so already.
	if info == nil {
		if info, err = c.DescribeClient(ctx, pin); err != nil {
			return common.Pin{}, err
		}
	}

	// Here we know for sure that the current binary has wrong hash (most likely
	// it is outdated). Fetch the new binary, verifying its hash matches the one
	// we expect.
	err = c.installClient(
		ctx, fs,
		common.MustNewHash(clientRef.HashAlgo),
		info.SignedURL,
		clientExe,
		clientRef.HexDigest)
	if err != nil {
		// Either a download error or hash mismatch.
		return common.Pin{}, errors.Fmt("when updating the CIPD client to %q: %w", targetVersion, err)
	}

	// The new fetched binary is valid.
	rememberClientRef(pin, clientRef)
	return pin, nil
}

func (c *clientImpl) RegisterInstance(ctx context.Context, pin common.Pin, src pkg.Source, attestation string, timeout time.Duration) (err error) {
	if timeout == 0 {
		timeout = CASFinalizationTimeout
	}

	ctx, done := ui.NewActivity(ctx, nil, "")
	defer func() {
		if err != nil {
			logging.Errorf(ctx, "Instance registration failed: %s", err)
			cipderr.AttachDetails(&err, cipderr.Details{
				Package: pin.PackageName,
				Version: pin.InstanceID,
			})
		}
		done()
	}()

	// attemptToRegister calls RegisterInstance RPC and logs the result.
	attemptToRegister := func() (*caspb.UploadOperation, error) {
		logging.Infof(ctx, "Registering %s", pin)
		resp, err := c.repo.RegisterInstance(ctx, &repopb.Instance{
			Package:      pin.PackageName,
			Instance:     common.InstanceIDToObjectRef(pin.InstanceID),
			Attestations: attestation,
		}, expectedCodes)
		if err != nil {
			return nil, c.rpcErr(err, nil)
		}
		switch resp.Status {
		case repopb.RegistrationStatus_REGISTERED:
			logging.Infof(ctx, "Instance %s was successfully registered", pin)
			return nil, nil
		case repopb.RegistrationStatus_ALREADY_REGISTERED:
			logging.Infof(
				ctx, "Instance %s is already registered by %s on %s",
				pin, resp.Instance.RegisteredBy,
				resp.Instance.RegisteredTs.AsTime().Local())
			return nil, nil
		case repopb.RegistrationStatus_NOT_UPLOADED:
			return resp.UploadOp, nil
		default:
			return nil, cipderr.RPC.Apply(errors.Fmt("unrecognized package registration status %s", resp.Status))
		}
	}

	// Attempt to register. May be asked to actually upload the file first.
	uploadOp, err := attemptToRegister()
	switch {
	case err != nil:
		return err
	case uploadOp == nil:
		return nil // no need to upload, the instance is registered
	}

	// The backend asked us to upload the data to CAS. Do it.
	if err := c.storage.upload(ctx, uploadOp.UploadUrl, io.NewSectionReader(src, 0, src.Size())); err != nil {
		return err
	}
	if err := c.finalizeUpload(ctx, uploadOp.OperationId, timeout); err != nil {
		return err
	}
	logging.Infof(ctx, "Successfully uploaded and verified %s", pin)

	// Try the registration again now that the file is uploaded to CAS. It should
	// succeed.
	switch uploadOp, err := attemptToRegister(); {
	case uploadOp != nil:
		return cipderr.RPC.Apply(errors.New("package file is uploaded, but servers asks us to upload it again"))
	default:
		return err
	}
}

// finalizeUpload repeatedly calls FinishUpload RPC until server reports that
// the uploaded file has been verified.
func (c *clientImpl) finalizeUpload(ctx context.Context, opID string, timeout time.Duration) error {
	ctx, cancel := clock.WithTimeout(ctx, timeout)
	defer cancel()

	sleep := time.Second
	for {
		select {
		case <-ctx.Done():
			return transient.Tag.Apply(cipderr.Timeout.Apply(
				errors.Fmt("timeout while waiting for CIPD service to finalize the upload")))
		default:
		}

		op, err := c.cas.FinishUpload(ctx, &caspb.FinishUploadRequest{
			UploadOperationId: opID,
		})
		switch {
		case status.Code(err) == codes.DeadlineExceeded:
			continue // this may be short RPC deadline, try again
		case err != nil:
			return c.rpcErr(err, nil)
		case op.Status == caspb.UploadStatus_PUBLISHED:
			return nil // verified!
		case op.Status == caspb.UploadStatus_ERRORED:
			return cipderr.CAS.Apply(errors. // fatal verification error
								Fmt("%s", op.ErrorMessage))
		case op.Status == caspb.UploadStatus_UPLOADING || op.Status == caspb.UploadStatus_VERIFYING:
			logging.Infof(ctx, "Verifying...")
			clock.Sleep(clock.Tag(ctx, "cipd-sleeping"), sleep)
			if sleep < 10*time.Second {
				sleep += 500 * time.Millisecond
			}
		default:
			return cipderr.RPC.Apply(errors.Fmt("unrecognized upload operation status %s", op.Status))
		}
	}
}

func (c *clientImpl) DescribeInstance(ctx context.Context, pin common.Pin, opts *DescribeInstanceOpts) (desc *InstanceDescription, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: pin.PackageName,
			Version: pin.InstanceID,
		})
	}()

	if err := common.ValidatePin(pin, common.AnyHash); err != nil {
		return nil, err
	}
	if opts == nil {
		opts = &DescribeInstanceOpts{}
	}

	resp, err := c.repo.DescribeInstance(ctx, &repopb.DescribeInstanceRequest{
		Package:                pin.PackageName,
		Instance:               common.InstanceIDToObjectRef(pin.InstanceID),
		RequireInfo:            opts.RequireInfo,
		DescribeRefs:           opts.DescribeRefs,
		DescribeTags:           opts.DescribeTags,
		DescribeProcessors:     opts.DescribeProcessors,
		DescribeMetadata:       opts.DescribeMetadata,
		OmitUnpermittedDetails: opts.OmitUnpermittedDetails,
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	return apiDescToInfo(resp), nil
}

func (c *clientImpl) DescribeClient(ctx context.Context, pin common.Pin) (desc *ClientDescription, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: pin.PackageName,
			Version: pin.InstanceID,
		})
	}()

	if err := common.ValidatePin(pin, common.AnyHash); err != nil {
		return nil, err
	}

	resp, err := c.repo.DescribeClient(ctx, &repopb.DescribeClientRequest{
		Package:  pin.PackageName,
		Instance: common.InstanceIDToObjectRef(pin.InstanceID),
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	return apiClientDescToInfo(resp), nil
}

func (c *clientImpl) SetRefWhenReady(ctx context.Context, ref string, pin common.Pin) (err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: pin.PackageName,
			Version: pin.InstanceID,
		})
	}()

	if err := common.ValidatePackageRef(ref); err != nil {
		return err
	}
	if err := common.ValidatePin(pin, common.AnyHash); err != nil {
		return err
	}

	ctx, done := ui.NewActivity(ctx, nil, "")
	defer done()

	logging.Infof(ctx, "Setting ref of %s: %q => %q", pin.PackageName, ref, pin.InstanceID)

	err = c.retryUntilReady(ctx, SetRefTimeout, func(ctx context.Context) error {
		_, err := c.repo.CreateRef(ctx, &repopb.Ref{
			Name:     ref,
			Package:  pin.PackageName,
			Instance: common.InstanceIDToObjectRef(pin.InstanceID),
		}, expectedCodes)
		return err
	})

	if err != nil {
		logging.Errorf(ctx, "Failed to set ref: %s", err)
	} else {
		logging.Infof(ctx, "Ref %q is set", ref)
	}
	return err
}

func (c *clientImpl) AttachTagsWhenReady(ctx context.Context, pin common.Pin, tags []string) (err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: pin.PackageName,
			Version: pin.InstanceID,
		})
	}()

	if err := common.ValidatePin(pin, common.AnyHash); err != nil {
		return err
	}
	if len(tags) == 0 {
		return nil
	}

	apiTags := make([]*repopb.Tag, len(tags))
	for i, t := range tags {
		var err error
		if apiTags[i], err = common.ParseInstanceTag(t); err != nil {
			return err
		}
	}

	ctx, done := ui.NewActivity(ctx, nil, "")
	defer done()

	if len(tags) == 1 {
		logging.Infof(ctx, "Attaching tag %q", tags[0])
	} else {
		for _, t := range tags {
			logging.Infof(ctx, "Will attach tag %q", t)
		}
		logging.Infof(ctx, "Attaching tags")
	}

	err = c.retryUntilReady(ctx, TagAttachTimeout, func(ctx context.Context) error {
		_, err := c.repo.AttachTags(ctx, &repopb.AttachTagsRequest{
			Package:  pin.PackageName,
			Instance: common.InstanceIDToObjectRef(pin.InstanceID),
			Tags:     apiTags,
		}, expectedCodes)
		return err
	})

	if err != nil {
		logging.Errorf(ctx, "Failed to attach tags: %s", err)
	} else {
		if len(tags) == 1 {
			logging.Infof(ctx, "Tag %q was attached", tags[0])
		} else {
			logging.Infof(ctx, "All tags were attached")
		}
	}
	return err
}

func (c *clientImpl) AttachMetadataWhenReady(ctx context.Context, pin common.Pin, md []Metadata) (err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: pin.PackageName,
			Version: pin.InstanceID,
		})
	}()

	if err := common.ValidatePin(pin, common.AnyHash); err != nil {
		return err
	}
	if len(md) == 0 {
		return nil
	}

	apiMD := make([]*repopb.InstanceMetadata, len(md))
	for i, m := range md {
		if err := common.ValidateInstanceMetadataKey(m.Key); err != nil {
			return err
		}
		if err := common.ValidateInstanceMetadataLen(len(m.Value)); err != nil {
			return errors.Fmt("bad metadata %q: %w", m.Key, err)
		}
		if err := common.ValidateContentType(m.ContentType); err != nil {
			return errors.Fmt("bad metadata %q: %w", m.Key, err)
		}
		apiMD[i] = &repopb.InstanceMetadata{
			Key:         m.Key,
			Value:       m.Value,
			ContentType: m.ContentType,
		}
	}

	ctx, done := ui.NewActivity(ctx, nil, "")
	defer done()

	if len(md) == 1 {
		logging.Infof(ctx, "Attaching metadata %q", md[0].Key)
	} else {
		for _, m := range md {
			logging.Infof(ctx, "Will attach metadata %q", m.Key)
		}
		logging.Infof(ctx, "Attaching metadata")
	}

	err = c.retryUntilReady(ctx, MetadataAttachTimeout, func(ctx context.Context) error {
		_, err := c.repo.AttachMetadata(ctx, &repopb.AttachMetadataRequest{
			Package:  pin.PackageName,
			Instance: common.InstanceIDToObjectRef(pin.InstanceID),
			Metadata: apiMD,
		}, expectedCodes)
		return err
	})

	if err != nil {
		logging.Errorf(ctx, "Failed to attach metadata: %s", err)
	} else {
		if len(md) == 1 {
			logging.Infof(ctx, "Metadata %q was attached", md[0].Key)
		} else {
			logging.Infof(ctx, "Metadata was attached")
		}
	}
	return err
}

// How long to wait between retries in retryUntilReady.
const retryDelay = 5 * time.Second

// retryUntilReady calls the callback and retries on FailedPrecondition errors,
// which indicate that the instance is not ready yet (still being processed by
// the backend).
func (c *clientImpl) retryUntilReady(ctx context.Context, timeout time.Duration, cb func(context.Context) error) error {
	ctx, cancel := clock.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		select {
		case <-ctx.Done():
			return cipderr.Timeout.Apply(errors.New("timeout while waiting for the instance to become ready"))
		default:
		}

		switch err := cb(ctx); {
		case err == nil:
			return nil
		case status.Code(err) == codes.DeadlineExceeded:
			continue // this may be short RPC deadline, try again
		case status.Code(err) == codes.FailedPrecondition: // the instance is not ready
			logging.Warningf(ctx, "Not ready: %s", c.rpcErr(err, nil))
			clock.Sleep(clock.Tag(ctx, "cipd-sleeping"), retryDelay)
		default:
			return c.rpcErr(err, nil)
		}
	}
}

func (c *clientImpl) SearchInstances(ctx context.Context, packageName string, tags []string) (list common.PinSlice, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: packageName,
		})
	}()

	if err := common.ValidatePackageName(packageName); err != nil {
		return nil, err
	}
	if len(tags) == 0 {
		return nil, errors.New("at least one tag is required")
	}

	apiTags := make([]*repopb.Tag, len(tags))
	for i, t := range tags {
		var err error
		if apiTags[i], err = common.ParseInstanceTag(t); err != nil {
			return nil, err
		}
	}

	resp, err := c.repo.SearchInstances(ctx, &repopb.SearchInstancesRequest{
		Package:  packageName,
		Tags:     apiTags,
		PageSize: 1000, // TODO(vadimsh): Support pagination on the c.
	}, expectedCodes)
	switch {
	case status.Code(err) == codes.NotFound: // no such package => no instances
		return nil, nil
	case err != nil:
		return nil, c.rpcErr(err, nil)
	}

	out := make(common.PinSlice, len(resp.Instances))
	for i, inst := range resp.Instances {
		out[i] = apiInstanceToInfo(inst).Pin
	}
	if resp.NextPageToken != "" {
		logging.Warningf(ctx, "Truncating the result only to first %d instances", len(resp.Instances))
	}
	return out, nil
}

func (c *clientImpl) ListInstances(ctx context.Context, packageName string) (enum InstanceEnumerator, err error) {
	details := cipderr.Details{Package: packageName}

	if err := common.ValidatePackageName(packageName); err != nil {
		cipderr.AttachDetails(&err, details)
		return nil, err
	}

	return &instanceEnumeratorImpl{
		fetch: func(ctx context.Context, limit int, cursor string) ([]InstanceInfo, string, error) {
			resp, err := c.repo.ListInstances(ctx, &repopb.ListInstancesRequest{
				Package:   packageName,
				PageSize:  int32(limit),
				PageToken: cursor,
			}, expectedCodes)
			if err != nil {
				err = c.rpcErr(err, nil)
				cipderr.AttachDetails(&err, details)
				return nil, "", err
			}
			instances := make([]InstanceInfo, len(resp.Instances))
			for i, inst := range resp.Instances {
				instances[i] = apiInstanceToInfo(inst)
			}
			return instances, resp.NextPageToken, nil
		},
	}, nil
}

func (c *clientImpl) FetchPackageRefs(ctx context.Context, packageName string) (refs []RefInfo, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: packageName,
		})
	}()

	if err := common.ValidatePackageName(packageName); err != nil {
		return nil, err
	}

	resp, err := c.repo.ListRefs(ctx, &repopb.ListRefsRequest{
		Package: packageName,
	}, expectedCodes)
	if err != nil {
		return nil, c.rpcErr(err, nil)
	}

	refs = make([]RefInfo, len(resp.Refs))
	for i, r := range resp.Refs {
		refs[i] = apiRefToInfo(r)
	}
	return refs, nil
}

func (c *clientImpl) FetchInstance(ctx context.Context, pin common.Pin) (src pkg.Source, err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: pin.PackageName,
			Version: pin.InstanceID,
		})
	}()

	if err := common.ValidatePin(pin, common.KnownHash); err != nil {
		return nil, err
	}

	ctx, done := ui.NewActivity(ctx, nil, "")
	defer done()

	cache, err := c.instanceCache(ctx)
	if err != nil {
		return nil, err
	}
	defer cache.Close(ctx)

	cache.RequestInstances(ctx, []*internal.InstanceRequest{
		{Context: ctx, Pin: pin, ServiceURL: c.ServiceURL},
	})
	res := cache.WaitInstance()

	if res.Err != nil {
		return nil, res.Err
	}
	return res.Source, nil
}

func (c *clientImpl) FetchInstanceTo(ctx context.Context, pin common.Pin, output io.WriteSeeker) (err error) {
	defer func() {
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: pin.PackageName,
			Version: pin.InstanceID,
		})
	}()

	if err := common.ValidatePin(pin, common.KnownHash); err != nil {
		return err
	}

	ctx, done := ui.NewActivity(ctx, nil, "")
	defer done()

	// Deal with no-cache situation first, it is simple - just fetch the instance
	// into the 'output'.
	if c.CacheDir == "" {
		return c.remoteFetchInstance(ctx, c.ServiceURL, pin, output)
	}

	// If using the cache, always fetch into the cache first, and then copy data
	// from the cache into the output.
	input, err := c.FetchInstance(ctx, pin)
	if err != nil {
		return err
	}
	defer func() {
		if err := input.Close(ctx, false); err != nil {
			logging.Warningf(ctx, "Failed to close the instance file: %s", err)
		}
	}()

	logging.Infof(ctx, "Copying the instance into the final destination...")
	if _, err = io.Copy(output, io.NewSectionReader(input, 0, input.Size())); err != nil {
		logging.Errorf(ctx, "Failed to copy the instance file: %s", err)
		return err
	}
	logging.Infof(ctx, "Successfully copied the instance %s", pin)
	return nil
}

// remoteFetchInstance fetches the package file into 'output' and verifies its
// hash along the way. Assumes 'pin' is already validated.
func (c *clientImpl) remoteFetchInstance(ctx context.Context, serviceURL string, pin common.Pin, output io.WriteSeeker) (err error) {
	if serviceURL != c.ServiceURL {
		return errors.Fmt("invalid remoteFetchInstance: bad service url: %q != %q", serviceURL, c.ServiceURL)
	}

	startTS := clock.Now(ctx)
	defer func() {
		if err != nil {
			logging.Errorf(ctx, "Failed to fetch %s: %s", pin, err)
			cipderr.AttachDetails(&err, cipderr.Details{
				Package: pin.PackageName,
				Version: pin.InstanceID,
			})
		} else {
			logging.Infof(ctx, "Fetched %s in %.1fs", pin, clock.Now(ctx).Sub(startTS).Seconds())
		}
	}()

	// We are going to check the hash of this instance, make sure we support the
	// corresponding hash algo. This check can fail if an older client is used
	// to repair a package that uses a newer hash algo, installed by a newer
	// client. In other cases an unsupported hash algo is detected sooner.
	err = common.ValidateInstanceID(pin.InstanceID, common.KnownHash)
	if err != nil {
		return
	}

	objRef := common.InstanceIDToObjectRef(pin.InstanceID)

	logging.Infof(ctx, "Resolving fetch URL for %s", pin)
	resp, err := c.repo.GetInstanceURL(ctx, &repopb.GetInstanceURLRequest{
		Package:  pin.PackageName,
		Instance: objRef,
	}, expectedCodes)
	if err != nil {
		return c.rpcErr(err, nil)
	}

	hash := common.MustNewHash(objRef.HashAlgo)
	if err = c.storage.download(ctx, resp.SignedUrl, output, hash); err != nil {
		return
	}

	// Make sure we fetched what we've asked for.
	if digest := common.HexDigest(hash); objRef.HexDigest != digest {
		err = cipderr.HashMismatch.Apply(errors.Fmt("package hash mismatch: expecting %q, got %q", objRef.HexDigest, digest))
	}
	return
}

func (c *clientImpl) FindDeployed(ctx context.Context) (common.PinSliceBySubdir, error) {
	return c.deployer.FindDeployed(ctx)
}

func (c *clientImpl) EnsurePackages(ctx context.Context, allPins common.PinSliceBySubdir, opts *EnsureOptions) (aMap ActionMap, err error) {
	if err = allPins.Validate(common.KnownHash); err != nil {
		return
	}

	realOpts := EnsureOptions{}
	if opts != nil {
		realOpts = *opts
	}
	if realOpts.Paranoia == "" {
		realOpts.Paranoia = NotParanoid
	} else if err = realOpts.Paranoia.Validate(); err != nil {
		return
	}

	c.BeginBatch(ctx)
	defer c.EndBatch(ctx)

	// Enumerate existing packages.
	existing, err := c.deployer.FindDeployed(ctx)
	if err != nil {
		return
	}

	// Figure out what needs to be updated and deleted, log it.
	aMap = buildActionPlan(allPins, existing, c.makeRepairChecker(ctx, realOpts.OverrideInstallMode, realOpts.Paranoia))
	if len(aMap) == 0 {
		if !realOpts.Silent {
			logging.Debugf(ctx, "Everything is up-to-date.")
		}
		return
	}

	// TODO(iannucci): ensure that no packages cross root boundaries
	if !realOpts.Silent {
		aMap.Log(ctx, false)
	}
	if realOpts.DryRun {
		if !realOpts.Silent {
			logging.Infof(ctx, "Dry run, not actually doing anything.")
		}
		return
	}

	var allErrors errors.MultiError
	reportActionErr := func(ctx context.Context, a pinAction, err error) {
		subdir := ""
		if a.subdir != "" {
			subdir = fmt.Sprintf(" in %q", a.subdir)
		}
		logging.Errorf(ctx, "Failed to %s %s%s: %s", a.action, a.pin.PackageName, subdir, err)

		err = errors.Fmt("failed to %s %s%s: %w", a.action, a.pin.PackageName, subdir, err)
		cipderr.AttachDetails(&err, cipderr.Details{
			Package: a.pin.PackageName,
			Version: a.pin.InstanceID,
			Subdir:  a.subdir,
		})
		allErrors = append(allErrors, err)

		aMap[a.subdir].Errors = append(aMap[a.subdir].Errors, ActionError{
			Action:       a.action,
			Pin:          a.pin,
			Error:        JSONError{err},
			ErrorCode:    cipderr.ToCode(err),
			ErrorDetails: cipderr.ToDetails(err),
		})
	}

	if c.ProxyURL != "" {
		logging.Infof(ctx, "Using CIPD proxy at %s", c.ProxyURL)
	}

	// Need a cache to fetch packages into.
	cache, err := c.instanceCache(ctx)
	if err != nil {
		return nil, err
	}
	defer cache.Close(ctx)

	// Figure out what pins we need to fetch and what to do with them once
	// they are fetched. Collect a list of packages to delete and "relink".
	perPinActions := aMap.perPinActions()

	// Enqueue deployment admission checks if have the plugin enabled. They will
	// be consulted later before unzipping fetched instances. This is just an
	// optimization to do checks in parallel with fetching and installing.
	if c.pluginAdmission != nil {
		if !realOpts.Silent {
			logging.Infof(ctx, "Using admission plugin %s", c.pluginAdmission.Executable())
		}
		defer c.doBatchAwareOp(ctx, batchAwareOpClearAdmissionCache)
		for _, a := range perPinActions.updates {
			c.pluginAdmission.CheckAdmission(a.pin)
		}
	}

	// Group all activities together so they get different IDs.
	activities := &ui.ActivityGroup{}

	// The state carried through the fetch task queue. Describes what needs to be
	// done once a package is fetched.
	type pinActionsState struct {
		checkCtx  context.Context    // the admission check context, if have it
		checkDone context.CancelFunc // called once the admission check is done
		unzipCtx  context.Context    // the installation activity context
		unzipDone context.CancelFunc // called once the unzipping is done
		updates   []pinAction        // what to do with it when we get it
		attempts  int                // incremented on a retry after detecting a corruption
	}

	// Start fetching all packages we will need. Need pre-populate all activities
	// in advance to allow `activities` group to calculate total number of them.
	reqs := make([]*internal.InstanceRequest, len(perPinActions.updates))
	for i, a := range perPinActions.updates {
		fetchCtx, fetchDone := ui.NewActivity(ctx, activities, "fetch")
		unzipCtx, unzipDone := ui.NewActivity(ctx, activities, "unzip")

		// Admission checks can potentially take some time, initialize an activity
		// for them. Use `check` since it has the same number of letters as
		// `fetch` and `unzip` so logs line up nicely.
		var checkCtx context.Context
		var checkDone context.CancelFunc
		if c.pluginAdmission != nil {
			checkCtx, checkDone = ui.NewActivity(ctx, activities, "check")
		}

		reqs[i] = &internal.InstanceRequest{
			Context:    fetchCtx,
			Done:       fetchDone,
			Pin:        a.pin,
			ServiceURL: c.ServiceURL,
			OpenAs:     internal.Instance,
			State: pinActionsState{
				checkCtx:  checkCtx,
				checkDone: checkDone,
				unzipCtx:  unzipCtx,
				unzipDone: unzipDone,
				updates:   a.updates,
			},
		}
	}
	cache.RequestInstances(ctx, reqs)

	// While packages are being fetched, do maintenance operations that do not
	// require package data (removals and restoration of broken symlinks).
	if len(perPinActions.maintenance) > 0 {
		ctx, done := ui.NewActivity(ctx, activities, "cleanup")
		for _, a := range perPinActions.maintenance {
			var err error
			switch a.action {
			case ActionRemove:
				err = c.deployer.RemoveDeployed(ctx, a.subdir, a.pin.PackageName)
			case ActionRelink:
				err = c.deployer.RepairDeployed(ctx, a.subdir, a.pin, realOpts.OverrideInstallMode, c.MaxThreads, deployer.RepairParams{
					ToRelink: a.repairPlan.ToRelink,
				})
			default:
				// The invariant of perPinActions().
				panic(fmt.Sprintf("impossible maintenance action %s", a.action))
			}
			if err != nil {
				reportActionErr(ctx, a, err)
			}
		}
		logging.Infof(ctx, "All cleanups done")
		done()
	}

	// As soon as some package data is fetched, perform all installations, updates
	// and repairs that needed it.
	for cache.HasPendingFetches() {
		res := cache.WaitInstance()
		state := res.State.(pinActionsState)
		checkCtx := state.checkCtx
		checkDone := state.checkDone
		unzipCtx := state.unzipCtx
		unzipDone := state.unzipDone
		deployErr := res.Err

		// Check if we are even allowed to install this package. Here `checkCtx` is
		// non-nil only if we have an admission plugin and it is a first attempt at
		// installing this particular pin. If admission fails, there'll be no
		// further attempts. If it succeeds, there's no need to recheck it again
		// on a retry.
		if checkCtx != nil {
			logging.Infof(checkCtx, "Checking if the package is admitted for installation")
			admErr := c.pluginAdmission.CheckAdmission(res.Pin).Wait(checkCtx)
			if admErr != nil {
				if status, ok := status.FromError(admErr); ok && status.Code() == codes.FailedPrecondition {
					deployErr = cipderr.NotAdmitted.Apply(errors.Fmt("not admitted: %s", status.Message()))
					logging.Errorf(checkCtx, "Not admitted: %s", status.Message())
				} else {
					deployErr = errors.Fmt("admission check failed unexpectedly: %w", admErr)
					logging.Errorf(checkCtx, "Admission check failed unexpectedly: %s", admErr)
				}
			} else {
				logging.Infof(checkCtx, "Admission check passed")
			}
			checkDone()
		}

		// Keep installing stuff as long as it keeps working (no errors).
		actionIdx := 0
		for deployErr == nil && actionIdx < len(state.updates) {
			switch a := state.updates[actionIdx]; a.action {
			case ActionInstall:
				_, deployErr = c.deployer.DeployInstance(unzipCtx, a.subdir, res.Instance, realOpts.OverrideInstallMode, c.MaxThreads)
			case ActionRepair:
				deployErr = c.deployer.RepairDeployed(unzipCtx, a.subdir, res.Pin, realOpts.OverrideInstallMode, c.MaxThreads, deployer.RepairParams{
					Instance:   res.Instance,
					ToRedeploy: a.repairPlan.ToRedeploy,
					ToRelink:   a.repairPlan.ToRelink,
				})
			default:
				// The invariant of perPinActions().
				panic(fmt.Sprintf("impossible update action %s", a.action))
			}
			if deployErr == nil {
				actionIdx++
			}
		}

		// Close the instance, marking it as corrupted if necessary. Note it may be
		// nil if res.Err above was non-nil.
		corruption := reader.IsCorruptionError(deployErr)
		if res.Instance != nil {
			res.Instance.Close(unzipCtx, corruption)
		}

		// If we've got a corrupted package, ask the cache to refetch it. We'll
		// resume operations from where we left (redoing the last failed one again).
		// Note that the cache should have removed the bad package from its
		// internals as soon as we closed it as corrupted above.
		//
		// Do it no more than once.
		if corruption && state.attempts < 1 {
			logging.Errorf(unzipCtx, "Failed to unzip %s, will refetch: %s", res.Pin.PackageName, deployErr)
			unzipDone()

			refetchCtx, refetchDone := ui.NewActivity(ctx, activities, "refetch")
			reunzipCtx, reunzipDone := ui.NewActivity(ctx, activities, "reunzip")

			// Note: no checkCtx and checkDone here, since we have already did the
			// admission check, it passed, and we don't need an activity for it
			// anymore.

			cache.RequestInstances(ctx, []*internal.InstanceRequest{
				{
					Context:    refetchCtx,
					Done:       refetchDone,
					Pin:        res.Pin,
					ServiceURL: c.ServiceURL,
					OpenAs:     internal.Instance,
					State: pinActionsState{
						unzipCtx:  reunzipCtx,
						unzipDone: reunzipDone,
						updates:   state.updates[actionIdx:],
						attempts:  state.attempts + 1,
					},
				},
			})
			continue
		}

		// If we are here, we are done with this pin (either installed or gave up).
		// Mark all unfinished actions as failed if necessary.
		if deployErr != nil {
			for ; actionIdx < len(state.updates); actionIdx++ {
				reportActionErr(unzipCtx, state.updates[actionIdx], deployErr)
			}
		}
		unzipDone()
	}

	// Opportunistically cleanup the trash left from previous installs.
	c.doBatchAwareOp(ctx, batchAwareOpCleanupTrash)

	if len(allErrors) == 0 {
		logging.Infof(ctx, "All changes applied.")
		return aMap, nil
	}
	return aMap, allErrors
}

// makeRepairChecker returns a function that decided whether we should attempt
// to repair an already installed package.
//
// The implementation depends on selected paranoia mode.
func (c *clientImpl) makeRepairChecker(ctx context.Context, OverrideInstallMode pkg.InstallMode, paranoia ParanoidMode) repairCB {
	if paranoia == NotParanoid {
		return func(string, common.Pin) *RepairPlan { return nil }
	}

	return func(subdir string, pin common.Pin) *RepairPlan {
		switch state, err := c.deployer.CheckDeployed(ctx, subdir, pin.PackageName, paranoia, WithoutManifest); {
		case err != nil:
			// This error is probably non-recoverable, but we'll try anyway and
			// properly fail later.
			return &RepairPlan{
				NeedsReinstall:  true,
				ReinstallReason: fmt.Sprintf("failed to check the package state: %s", err),
			}
		case !state.Deployed:
			// This should generally not happen. Can probably happen if two clients
			// are messing with same .cipd/* directory concurrently.
			return &RepairPlan{
				NeedsReinstall:  true,
				ReinstallReason: "the package is not deployed at all",
			}
		case state.Pin.InstanceID != pin.InstanceID:
			// Same here.
			return &RepairPlan{
				NeedsReinstall:  true,
				ReinstallReason: fmt.Sprintf("expected to see instance %q, but saw %q", pin.InstanceID, state.Pin.InstanceID),
			}
		case OverrideInstallMode != "" && state.ActualInstallMode != OverrideInstallMode:
			// This package is installed at the right version, but not with the
			// requested override install mode.
			return &RepairPlan{
				NeedsReinstall:  true,
				ReinstallReason: fmt.Sprintf("the package is not deployed in %s-mode (override)", OverrideInstallMode),
			}
		case OverrideInstallMode == "" && state.ActualInstallMode != state.InstallMode:
			// This package is installed at the right version, but not with its
			// native install mode (and we haven't been provided with an override).
			return &RepairPlan{
				NeedsReinstall:  true,
				ReinstallReason: fmt.Sprintf("the package is not deployed in %s-mode (intended)", state.InstallMode),
			}
		case len(state.ToRedeploy) != 0 || len(state.ToRelink) != 0:
			// Have some corrupted files that need to be repaired.
			return &RepairPlan{
				ToRedeploy: state.ToRedeploy,
				ToRelink:   state.ToRelink,
			}
		default:
			return nil // the package needs no repairs
		}
	}
}

////////////////////////////////////////////////////////////////////////////////
// pRPC error handling.

// gRPC errors that may be returned by repopb.RepositoryClient that we recognize
// and handle ourselves. They will not be logged by the pRPC library.
var expectedCodes = prpc.ExpectedCode(
	codes.Aborted,
	codes.AlreadyExists,
	codes.Canceled,
	codes.FailedPrecondition,
	codes.NotFound,
	codes.PermissionDenied,
)

// rpcErr takes gRPC errors and returns an annotated CIPD error with human
// readable string representations for CLI error messages.
//
// It strips scary looking gRPC framing around the error message and attaches
// an appropriate cipderr tag.
func (c *clientImpl) rpcErr(err error, specialCodes map[codes.Code]cipderr.Code) error {
	if err == nil {
		return nil
	}

	status, ok := status.FromError(err)
	if !ok {
		return err
	}

	var tag cipderr.Code
	switch status.Code() {
	case codes.Unknown, codes.Internal, codes.Unavailable:
		tag = cipderr.BackendUnavailable
	case codes.DeadlineExceeded, codes.Canceled:
		tag = cipderr.Timeout
	case codes.InvalidArgument:
		tag = cipderr.BadArgument
	case codes.PermissionDenied, codes.Unauthenticated:
		tag = cipderr.Auth
	case codes.NotFound:
		tag = cipderr.InvalidVersion
	default:
		tag = cipderr.RPC
	}

	// Errors for some particular RPCs map better to different codes.
	if special, ok := specialCodes[status.Code()]; ok {
		tag = special
	}

	if tag == cipderr.Auth && c.LoginInstructions != "" && !isBackendProblem(status) {
		return tag.Apply(errors.Fmt("%s, %s", status.Message(), c.LoginInstructions))
	}

	return tag.Apply(errors.New(status.Message()))
}

// isBackendProblem is true if the client can't solve the problem.
func isBackendProblem(s *status.Status) bool {
	// TODO: Use structured error details.
	return s.Code() == codes.PermissionDenied && strings.Contains(s.Message(), "check billing project configuration")
}
