// Copyright 2026 The LUCI Authors.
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

// Package uitest constructs an in-memory CIPD backend and Web UI server
// populated from fixture files under testdata/ for both automated UI tests and
// interactive local browser inspection.
package uitest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/errors"
	realmsconf "go.chromium.org/luci/common/proto/realms"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/config/cfgclient"
	cfgmem "go.chromium.org/luci/config/impl/memory"
	"go.chromium.org/luci/config/validation"
	"go.chromium.org/luci/config/vars"
	"go.chromium.org/luci/gae/filter/txndefer"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/caching"
	"go.chromium.org/luci/server/cfgcache"
	"go.chromium.org/luci/server/module"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/secrets"
	"go.chromium.org/luci/server/secrets/testsecrets"
	"go.chromium.org/luci/server/tq"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl"
	"go.chromium.org/luci/cipd/appengine/impl/bootstrap"
	"go.chromium.org/luci/cipd/appengine/impl/metadata"
	"go.chromium.org/luci/cipd/appengine/impl/model"
	"go.chromium.org/luci/cipd/appengine/impl/prefixcfg"
	"go.chromium.org/luci/cipd/appengine/impl/repo"
	"go.chromium.org/luci/cipd/appengine/impl/vsa"
	"go.chromium.org/luci/cipd/appengine/ui"
	"go.chromium.org/luci/cipd/client/cipd/builder"
	cipdfs "go.chromium.org/luci/cipd/client/cipd/fs"
	"go.chromium.org/luci/cipd/common"

	// Register datastore transactional TQ tasks used by repo.Public.
	_ "go.chromium.org/luci/server/tq/txn/datastore"
)

// DefaultTestTime is the deterministic clock time used by [MustNew] in tests.
var DefaultTestTime = time.Date(2026, time.October, 22, 12, 0, 0, 0, time.UTC)

// Options configures a fake UI environment.
type Options struct {
	// DataDir is the path to the content directory (defaults to DefaultDataDir()).
	DataDir string
	// TemplatesDir is the path to frontend HTML templates (defaults to DefaultTemplatesDir()).
	TemplatesDir string
	// StaticDir is the path to frontend static assets (defaults to DefaultStaticDir()).
	StaticDir string
	// Now, if non-zero, fixes the server clock to this timestamp. When zero, the
	// server uses real wall-clock time and anchors seeded timestamps relative to
	// time.Now().
	Now time.Time
	// AuthServiceURL overrides the Auth Service root URL exposed by the fake
	// AuthDB (defaults to "https://auth.example.com").
	AuthServiceURL string
	// ReloadTemplates, if true, reloads HTML templates from disk on every HTTP
	// request (intended for single-user interactive uidemo development; not safe
	// for concurrent requests).
	ReloadTemplates bool
}

// Env holds an initialized in-memory CIPD UI server and seeded data index.
type Env struct {
	Handler    http.Handler
	Services   *impl.Services
	KnownUsers []string

	ctx       context.Context
	instances map[string]map[string]string // pkg => subfolder => instanceID

	cfgMu    sync.Mutex
	dataDir  string
	appID    string
	cfgFiles map[config.Set]cfgmem.Files
	reg      *cfgcache.Registry
}

// DefaultDataDir returns the default testdata directory path next to this package.
func DefaultDataDir() string {
	return filepath.Join(packageDir(), "testdata")
}

// DefaultTemplatesDir returns the cipd/appengine/frontend/templates path.
func DefaultTemplatesDir() string {
	return filepath.Join(packageDir(), "..", "..", "frontend", "templates")
}

// DefaultStaticDir returns the cipd/appengine/frontend/static path.
func DefaultStaticDir() string {
	return filepath.Join(packageDir(), "..", "..", "frontend", "static")
}

func packageDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	return filepath.Dir(file)
}

// MustNew constructs a new [Env] with deterministic [DefaultTestTime] for unit tests.
func MustNew(t testing.TB) *Env {
	t.Helper()
	env, err := New(t.Context(), &Options{Now: DefaultTestTime})
	if err != nil {
		t.Fatalf("uitest.New failed: %v", err)
	}
	return env
}

// New constructs and populates a new [Env] from disk fixtures.
func New(ctx context.Context, opts *Options) (*Env, error) {
	if opts == nil {
		opts = &Options{}
	}
	dataDir := cmp.Or(opts.DataDir, DefaultDataDir())
	templatesDir := cmp.Or(opts.TemplatesDir, DefaultTemplatesDir())
	staticDir := cmp.Or(opts.StaticDir, DefaultStaticDir())

	seedBase := opts.Now.UTC()
	if seedBase.IsZero() {
		seedBase = clock.Now(ctx).UTC()
	}

	// 1. Load global prefixes.cfg, groups.json, and per-project cipd.cfg + realms.cfg.
	const appID = "cipd-uidemo"

	serviceCfgFiles, projectCfgFiles, err := readConfigFiles(dataDir, appID)
	if err != nil {
		return nil, err
	}

	var groups map[string][]string
	if groupsRaw, err := os.ReadFile(filepath.Join(dataDir, "groups.json")); err == nil {
		if err := json.Unmarshal(groupsRaw, &groups); err != nil {
			return nil, errors.Fmt("parsing groups.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Fmt("reading groups.json: %w", err)
	}

	projectRealms := make(map[string]*realmsconf.RealmsCfg)
	projectsDir := filepath.Join(dataDir, "projects")
	if projEntries, err := os.ReadDir(projectsDir); err == nil {
		for _, ent := range projEntries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			proj := ent.Name()
			projDir := filepath.Join(projectsDir, proj)

			if realmsRaw, err := os.ReadFile(filepath.Join(projDir, "realms.cfg")); err == nil {
				parsed := &realmsconf.RealmsCfg{}
				if err := prototext.Unmarshal(realmsRaw, parsed); err != nil {
					return nil, errors.Fmt("parsing projects/%s/realms.cfg: %w", proj, err)
				}
				projectRealms[proj] = parsed
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, errors.Fmt("reading projects/%s/realms.cfg: %w", proj, err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, errors.Fmt("reading projects dir: %w", err)
	}

	users := stringset.New(16)
	authServiceURL := cmp.Or(opts.AuthServiceURL, fakeAuthServiceURL)
	snapDB, err := buildSnapshotDB(groups, projectRealms, users, authServiceURL)
	if err != nil {
		return nil, err
	}

	// 2. Initialize base context (in-memory datastore, cfgcache, authDB, secrets).
	ctx = memory.UseWithAppID(ctx, "dev~"+appID)
	ctx = txndefer.FilterRDS(ctx)
	datastore.GetTestable(ctx).AutoIndex(true)
	datastore.GetTestable(ctx).Consistent(true)
	if !opts.Now.IsZero() {
		ctx, _ = testclock.UseTime(ctx, opts.Now.UTC())
	}
	ctx = caching.WithEmptyProcessCache(ctx)
	ctx = secrets.Use(ctx, &testsecrets.Store{})
	ctx = auth.Initialize(ctx, &auth.Config{
		DBProvider: func(context.Context) (authdb.DB, error) {
			return snapDB, nil
		},
	})
	memCfg := cfgmem.New(serviceCfgFiles)
	cfgmem.SetServiceURL(memCfg, &url.URL{Path: "/_config"})
	ctx = cfgclient.Use(ctx, memCfg)

	vs := &vars.VarSet{}
	vs.Register("appid", func(context.Context) (string, error) { return appID, nil })
	vs.Register("cipdCfgFileName", func(context.Context) (string, error) { return "cipd", nil })

	r := router.New()
	authMethod := &fakeAuthMethod{}

	reg := &cfgcache.Registry{}
	pcfg := prefixcfg.RegisterConfig(reg)
	bcfg := bootstrap.RegisterConfig(reg)
	cfgMod := cfgcache.NewModule(&cfgcache.ModuleOptions{
		Registry:         reg,
		Vars:             vs,
		Rules:            &validation.RuleSet{Vars: vs},
		DisableCron:      true,
		StatusAdminGroup: "administrators",
	})
	if _, err := cfgMod.Initialize(ctx, &cfgcacheHost{routes: r, cookieAuth: authMethod}, module.HostOptions{}); err != nil {
		return nil, errors.Fmt("initializing cfgcache: %w", err)
	}
	// Ingest and refresh service config first so prefixes.cfg is in memory before
	// project configs are validated and transformed.
	if err := reg.IngestToStorage(ctx); err != nil {
		return nil, errors.Fmt("ingesting service config: %w", err)
	}
	if err := reg.RefreshInMemory(ctx); err != nil {
		return nil, errors.Fmt("refreshing service config in memory: %w", err)
	}
	maps.Copy(serviceCfgFiles, projectCfgFiles)
	if err := reg.IngestToStorage(ctx); err != nil {
		return nil, errors.Fmt("ingesting project configs: %w", err)
	}
	if err := reg.RefreshInMemory(ctx); err != nil {
		return nil, errors.Fmt("refreshing project configs in memory: %w", err)
	}

	// 3. Instantiate real CIPD repository service.
	memCAS := newMemoryCAS()
	disp := &tq.Dispatcher{}
	publicRepo := repo.Public(memCAS, pcfg, bcfg, disp, vsa.NewClient())
	svc := &impl.Services{
		InternalCAS: memCAS,
		PublicRepo:  publicRepo,
	}

	// 4. Populate legacy prefix metadata, instances, tags, metadata, and refs.
	instances := make(map[string]map[string]string)
	if err := populatePackages(ctx, filepath.Join(dataDir, "packages"), seedBase, memCAS, instances, users); err != nil {
		return nil, err
	}
	datastore.GetTestable(ctx).CatchupIndexes()

	knownUsers := users.ToSortedSlice()

	// 5. Build HTTP router with UI, static files, CAS downloads, and demo auth.
	srv := &server.Server{
		Options: server.Options{
			Prod:             !opts.ReloadTemplates,
			ContainerImageID: "local/uidemo:dev",
		},
		Routes:     r,
		CookieAuth: authMethod,
	}
	ui.InstallHandlers(srv, svc, templatesDir)
	r.Static("/static", nil, http.Dir(staticDir))
	memCAS.installRoutes(r)
	installAuthRoutes(r, knownUsers)
	installConfigRoutes(r, dataDir, appID)

	env := &Env{
		Services:   svc,
		KnownUsers: knownUsers,
		ctx:        ctx,
		instances:  instances,
		dataDir:    dataDir,
		appID:      appID,
		cfgFiles:   serviceCfgFiles,
		reg:        reg,
	}
	env.Handler = http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && req.URL.Path == cfgcache.StatusIngestPath {
			env.cfgMu.Lock()
			defer env.cfgMu.Unlock()
			if err := reloadConfigFiles(dataDir, appID, serviceCfgFiles); err != nil {
				http.Error(rw, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		reqCtx := env.ctx
		if req.Context().Done() != nil {
			var cancel context.CancelFunc
			reqCtx, cancel = context.WithCancel(env.ctx)
			defer cancel()
			stop := context.AfterFunc(req.Context(), cancel)
			defer stop()
		}
		reqCtx, err := applyFakeUserParam(reqCtx, rw, req)
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		r.ServeHTTP(rw, req.WithContext(reqCtx))
	})
	return env, nil
}

// RefreshConfigs reloads fixture config files from disk, ingests them into
// storage, and refreshes the in-memory cfgcache pipelines.
func (e *Env) RefreshConfigs(ctx context.Context) error {
	e.cfgMu.Lock()
	defer e.cfgMu.Unlock()

	refreshCtx := e.ctx
	if ctx.Done() != nil {
		var cancel context.CancelFunc
		refreshCtx, cancel = context.WithCancel(e.ctx)
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
	}

	reloadErr := reloadConfigFiles(e.dataDir, e.appID, e.cfgFiles)
	var ingestErr error
	if reloadErr == nil {
		ingestErr = e.reg.IngestToStorage(refreshCtx)
	}
	refreshErr := e.reg.RefreshInMemory(refreshCtx)
	return errors.Join(reloadErr, ingestErr, refreshErr)
}

// InstanceID returns the built CIPD Instance ID for `.instances/<instSub>` in `pkg`.
func (e *Env) InstanceID(pkg, instSub string) string {
	bySub, ok := e.instances[pkg]
	if !ok {
		panic(fmt.Sprintf("unknown seeded package %q", pkg))
	}
	iid, ok := bySub[instSub]
	if !ok {
		panic(fmt.Sprintf("unknown seeded instance subfolder %q in package %q", instSub, pkg))
	}
	return iid
}

// Get executes an HTTP GET request as anonymous (unless `path` already includes `?fakeuser=...`).
func (e *Env) Get(t testing.TB, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	e.Handler.ServeHTTP(rec, req)
	return rec
}

// GetAs executes an HTTP GET request authenticated as `email` via `?fakeuser=<email>`
// (pass `""` for anonymous).
func (e *Env) GetAs(t testing.TB, email, path string) *httptest.ResponseRecorder {
	t.Helper()
	u, err := url.Parse(path)
	if err != nil {
		t.Fatalf("bad path %q: %v", path, err)
	}
	q := u.Query()
	q.Set(FakeUserQueryParam, email)
	u.RawQuery = q.Encode()
	return e.Get(t, u.String())
}

func populatePackages(
	baseCtx context.Context,
	packagesRoot string,
	seedBase time.Time,
	memCAS *memoryCAS,
	instances map[string]map[string]string,
	users stringset.Set,
) error {
	if _, err := os.Stat(packagesRoot); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	metaStore := metadata.GetStorage()
	return filepath.WalkDir(packagesRoot, func(dir string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		if dir != packagesRoot && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}

		rel, err := filepath.Rel(packagesRoot, dir)
		if err != nil {
			return err
		}
		prefix := ""
		if rel != "." {
			prefix = filepath.ToSlash(rel)
		}

		// 1. Optional .metadata.json (legacy prefix ACLs).
		metaPath := filepath.Join(dir, ".metadata.json")
		if rawMeta, err := os.ReadFile(metaPath); err == nil {
			if prefix == "" {
				return errors.New("root packages directory cannot contain .metadata.json")
			}
			acls, err := parseMetadataJSON(rawMeta, users)
			if err != nil {
				return errors.Fmt("parsing %s: %w", metaPath, err)
			}
			metaCtx, _ := testclock.UseTime(baseCtx, seedBase.Add(-3*time.Hour))
			if _, err := metaStore.UpdateMetadata(metaCtx, prefix, func(_ context.Context, m *repopb.PrefixMetadata) error {
				m.Acls = acls
				m.UpdateUser = "user:admin@example.com"
				m.UpdateTime = timestamppb.New(seedBase.Add(-3 * time.Hour))
				return nil
			}); err != nil {
				return errors.Fmt("storing metadata for %q: %w", prefix, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		// 2. Optional .instances/ directory.
		instRoot := filepath.Join(dir, ".instances")
		if entries, err := os.ReadDir(instRoot); err == nil {
			if prefix == "" {
				return errors.New("root packages directory cannot contain .instances")
			}
			var subDirs []string
			subDirSet := stringset.New(len(entries))
			for _, ent := range entries {
				if ent.IsDir() && !strings.HasPrefix(ent.Name(), ".") {
					subDirs = append(subDirs, ent.Name())
					subDirSet.Add(ent.Name())
				}
			}
			// Verify any sidecar files (.tags.json / .metadata.json) match an instance dir.
			for _, ent := range entries {
				if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				switch {
				case strings.HasSuffix(ent.Name(), ".tags.json"):
					target := strings.TrimSuffix(ent.Name(), ".tags.json")
					if !subDirSet.Has(target) {
						return errors.Fmt("%s/%s has no matching instance directory %q", instRoot, ent.Name(), target)
					}
				case strings.HasSuffix(ent.Name(), ".metadata.json"):
					target := strings.TrimSuffix(ent.Name(), ".metadata.json")
					if !subDirSet.Has(target) {
						return errors.Fmt("%s/%s has no matching instance directory %q", instRoot, ent.Name(), target)
					}
				default:
					return errors.Fmt("unexpected file %s/%s in .instances", instRoot, ent.Name())
				}
			}

			slices.SortFunc(subDirs, compareNatural)
			instances[prefix] = make(map[string]string, len(subDirs))

			for idx, sub := range subDirs {
				instTime := seedBase.Add(-2*time.Hour - time.Duration(len(subDirs)-1-idx)*time.Minute)
				iid, err := seedSingleInstance(baseCtx, prefix, filepath.Join(instRoot, sub), instRoot, sub, instTime, memCAS)
				if err != nil {
					return errors.Fmt("seeding %s (.instances/%s): %w", prefix, sub, err)
				}
				instances[prefix][sub] = iid
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		// 3. Optional .refs.json (refName => instance subfolder).
		refsPath := filepath.Join(dir, ".refs.json")
		if rawRefs, err := os.ReadFile(refsPath); err == nil {
			var refMap map[string]string
			if err := json.Unmarshal(rawRefs, &refMap); err != nil {
				return errors.Fmt("parsing %s: %w", refsPath, err)
			}
			refTime := seedBase.Add(-2 * time.Hour)
			refCtx, _ := testclock.UseTime(baseCtx, refTime)
			refCtx = auth.WithState(refCtx, &authtest.FakeState{
				Identity: "user:bot@example.com",
			})
			for _, refName := range slices.Sorted(maps.Keys(refMap)) {
				if err := common.ValidatePackageRef(refName); err != nil {
					return errors.Fmt("%s: bad ref %q: %w", refsPath, refName, err)
				}
				sub := refMap[refName]
				iid, ok := instances[prefix][sub]
				if !ok {
					return errors.Fmt("%s: ref %q points to unknown instance %q", refsPath, refName, sub)
				}
				inst := &model.Instance{
					InstanceID: iid,
					Package:    model.PackageKey(refCtx, prefix),
				}
				if err := model.SetRef(refCtx, refName, inst); err != nil {
					return errors.Fmt("%s: setting ref %q: %w", refsPath, refName, err)
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		return nil
	})
}

func seedSingleInstance(
	baseCtx context.Context,
	pkgName string,
	subPath string,
	instRoot string,
	subName string,
	instTime time.Time,
	memCAS *memoryCAS,
) (string, error) {
	var files []cipdfs.File
	err := filepath.WalkDir(subPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(subPath, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files = append(files, cipdfs.NewTestFile(filepath.ToSlash(rel), string(data), cipdfs.TestFileOpts{}))
		return nil
	})
	if err != nil {
		return "", err
	}
	slices.SortFunc(files, func(a, b cipdfs.File) int {
		return strings.Compare(a.Name(), b.Name())
	})

	uploaderCtx, _ := testclock.UseTime(baseCtx, instTime)
	uploaderCtx = auth.WithState(uploaderCtx, &authtest.FakeState{
		Identity: "user:uploader@example.com",
	})

	var zipBuf bytes.Buffer
	pin, err := builder.BuildInstance(uploaderCtx, builder.Options{
		Input:            files,
		Output:           &zipBuf,
		PackageName:      pkgName,
		CompressionLevel: 5,
	})
	if err != nil {
		return "", errors.Fmt("building instance zip: %w", err)
	}
	memCAS.put(pin.InstanceID, zipBuf.Bytes())

	instEnt := &model.Instance{
		InstanceID:   pin.InstanceID,
		Package:      model.PackageKey(uploaderCtx, pkgName),
		RegisteredBy: "user:uploader@example.com",
		RegisteredTs: instTime,
	}
	if _, instEnt, err = model.RegisterInstance(uploaderCtx, instEnt, nil, nil); err != nil {
		return "", errors.Fmt("registering instance: %w", err)
	}

	botCtx, _ := testclock.UseTime(baseCtx, instTime)
	botCtx = auth.WithState(botCtx, &authtest.FakeState{
		Identity: "user:bot@example.com",
	})

	// Optional <subName>.tags.json.
	tagsPath := filepath.Join(instRoot, subName+".tags.json")
	if rawTags, err := os.ReadFile(tagsPath); err == nil {
		var tagStrs []string
		if err := json.Unmarshal(rawTags, &tagStrs); err != nil {
			return "", errors.Fmt("parsing %s: %w", tagsPath, err)
		}
		if len(tagStrs) > 0 {
			tags := make([]*repopb.Tag, len(tagStrs))
			for i, s := range tagStrs {
				tags[i], err = common.ParseInstanceTag(s)
				if err != nil {
					return "", errors.Fmt("%s: bad tag %q: %w", tagsPath, s, err)
				}
			}
			if err := model.AttachTags(botCtx, instEnt, tags); err != nil {
				return "", errors.Fmt("attaching tags: %w", err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	// Optional <subName>.metadata.json.
	mdPath := filepath.Join(instRoot, subName+".metadata.json")
	if rawMD, err := os.ReadFile(mdPath); err == nil {
		var mdMap map[string]string
		if err := json.Unmarshal(rawMD, &mdMap); err != nil {
			return "", errors.Fmt("parsing %s: %w", mdPath, err)
		}
		if len(mdMap) > 0 {
			var mdList []*repopb.InstanceMetadata
			for _, k := range slices.Sorted(maps.Keys(mdMap)) {
				if err := common.ValidateInstanceMetadataKey(k); err != nil {
					return "", errors.Fmt("%s: bad metadata key %q: %w", mdPath, k, err)
				}
				mdList = append(mdList, &repopb.InstanceMetadata{
					Key:         k,
					Value:       []byte(mdMap[k]),
					ContentType: "text/plain",
				})
			}
			if err := model.AttachMetadata(uploaderCtx, instEnt, mdList); err != nil {
				return "", errors.Fmt("attaching metadata: %w", err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	return pin.InstanceID, nil
}

func parseMetadataJSON(raw []byte, users stringset.Set) ([]*repopb.PrefixMetadata_ACL, error) {
	var roleMap map[string][]string
	if err := json.Unmarshal(raw, &roleMap); err != nil {
		return nil, err
	}

	byRole := make(map[repopb.Role][]string, len(roleMap))
	for rawRole, rawPrincipals := range roleMap {
		role, err := parseLegacyRole(rawRole)
		if err != nil {
			return nil, err
		}
		var norm []string
		for _, p := range rawPrincipals {
			switch {
			case p == "anonymous":
				p = "anonymous:anonymous"
			case !strings.Contains(p, ":") && strings.Contains(p, "@"):
				p = "user:" + p
			}
			recordUserPrincipal(users, p)
			norm = append(norm, p)
		}
		byRole[role] = append(byRole[role], norm...)
	}

	var out []*repopb.PrefixMetadata_ACL
	for _, r := range slices.Sorted(maps.Keys(byRole)) {
		if len(byRole[r]) == 0 {
			continue
		}
		out = append(out, &repopb.PrefixMetadata_ACL{
			Role:       r,
			Principals: byRole[r],
		})
	}
	return out, nil
}

func parseLegacyRole(s string) (repopb.Role, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "READER", "ROLE_READER":
		return repopb.Role_READER, nil
	case "WRITER", "ROLE_WRITER":
		return repopb.Role_WRITER, nil
	case "OWNER", "ROLE_OWNER":
		return repopb.Role_OWNER, nil
	default:
		return repopb.Role_ROLE_UNSPECIFIED, errors.Fmt("unknown legacy role %q", s)
	}
}

func compareNatural(a, b string) int {
	ai, aErr := strconv.Atoi(a)
	bi, bErr := strconv.Atoi(b)
	if aErr == nil && bErr == nil {
		return cmp.Compare(ai, bi)
	}
	return strings.Compare(a, b)
}

type cfgcacheHost struct {
	module.Host
	routes     *router.Router
	cookieAuth auth.Method
}

func (h *cfgcacheHost) Routes() *router.Router                        { return h.routes }
func (h *cfgcacheHost) CookieAuth() auth.Method                       { return h.cookieAuth }
func (h *cfgcacheHost) RunInBackground(string, func(context.Context)) {}

func reloadConfigFiles(dataDir, appID string, dst map[config.Set]cfgmem.Files) error {
	svcFiles, projFiles, err := readConfigFiles(dataDir, appID)
	if err != nil {
		return err
	}
	clear(dst)
	maps.Copy(dst, svcFiles)
	maps.Copy(dst, projFiles)
	return nil
}

func readConfigFiles(dataDir, appID string) (svcFiles, projFiles map[config.Set]cfgmem.Files, err error) {
	prefixesRaw, err := os.ReadFile(filepath.Join(dataDir, "prefixes.cfg"))
	if err != nil {
		return nil, nil, errors.Fmt("reading prefixes.cfg: %w", err)
	}
	svcSet := cfgmem.Files{
		"prefixes.cfg": string(prefixesRaw),
	}
	if bootstrapRaw, err := os.ReadFile(filepath.Join(dataDir, "bootstrap.cfg")); err == nil {
		svcSet["bootstrap.cfg"] = string(bootstrapRaw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, errors.Fmt("reading bootstrap.cfg: %w", err)
	}
	svcFiles = map[config.Set]cfgmem.Files{
		config.Set("services/" + appID): svcSet,
	}
	projFiles = make(map[config.Set]cfgmem.Files)
	projectsDir := filepath.Join(dataDir, "projects")
	if projEntries, err := os.ReadDir(projectsDir); err == nil {
		for _, ent := range projEntries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			proj := ent.Name()
			if cipdCfgRaw, err := os.ReadFile(filepath.Join(projectsDir, proj, "cipd.cfg")); err == nil {
				projFiles[config.Set("projects/"+proj)] = cfgmem.Files{
					"cipd.cfg": string(cipdCfgRaw),
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, nil, errors.Fmt("reading projects/%s/cipd.cfg: %w", proj, err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, errors.Fmt("reading projects dir: %w", err)
	}
	return svcFiles, projFiles, nil
}
