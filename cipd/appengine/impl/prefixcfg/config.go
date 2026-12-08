// Copyright 2025 The LUCI Authors.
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

package prefixcfg

import (
	"cmp"
	"context"
	"iter"
	"regexp"

	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/config/validation"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/realms"
	"go.chromium.org/luci/server/cfgcache"
	"go.chromium.org/luci/server/cfgcache/dsstore"

	configpb "go.chromium.org/luci/cipd/api/config/v1"
	"go.chromium.org/luci/cipd/appengine/impl/prefix"
	"go.chromium.org/luci/cipd/appengine/impl/rpcacl"
	"go.chromium.org/luci/cipd/common"
)

var prefixesCfgFile = &cfgcache.SingleFile[*configpb.PrefixesConfigFile]{
	Path: "prefixes.cfg",
}

var defaultServiceData, _ = transformServiceConfig(nil)

var serviceConfig = &cfgcache.ServicePipeline[*configpb.PrefixesConfigFile, *serviceConfigData]{
	ID:                 "cipd-prefixes",
	Store:              &dsstore.Store[*configpb.PrefixesConfigFile]{},
	Files:              []cfgcache.File{prefixesCfgFile},
	TransformVersion:   2,
	ToMemoryMinVersion: 2,
	ToMemoryMaxVersion: 2,
	Transform: func(c *validation.Context, snap *cfgcache.Snapshot) (*configpb.PrefixesConfigFile, error) {
		msg := prefixesCfgFile.Get(snap)
		validateServiceConfig(c, msg)
		return msg, nil
	},
	ToMemory: func(ctx context.Context, cs config.Set, msg *configpb.PrefixesConfigFile) (*serviceConfigData, error) {
		return transformServiceConfig(msg)
	},
	MemoryDefault: func() *serviceConfigData {
		return defaultServiceData
	},
}

var projectCfgFile = &cfgcache.SingleFile[*configpb.ProjectConfigFile]{
	Path: "${cipdCfgFileName}.cfg",
}

func RegisterConfig(reg *cfgcache.Registry) *Config {
	svcHandle := serviceConfig.Register(reg)
	projectConfig := &cfgcache.ProjectPipeline[*configpb.ProjectConfigFile, *prefix.Tree[string]]{
		ID:                 "cipd-project",
		Store:              &dsstore.Store[*configpb.ProjectConfigFile]{},
		Files:              []cfgcache.File{projectCfgFile},
		TransformVersion:   1,
		ToMemoryMaxVersion: 1,
		Transform: func(c *validation.Context, snap *cfgcache.Snapshot) (*configpb.ProjectConfigFile, error) {
			msg := projectCfgFile.Get(snap)
			// This is optional, so ignore the error if any is given.
			svcCfg, _ := svcHandle.GetData(c.Context)
			var svcTree *prefix.Tree[*ServiceEntry]
			if svcCfg != nil {
				svcTree = svcCfg.prefixes
			}
			validateProjectConfig(c, msg, svcTree, snap.ConfigSet().Project())
			return msg, nil
		},
		ToMemory: func(ctx context.Context, cs config.Set, msg *configpb.ProjectConfigFile) (*prefix.Tree[string], error) {
			return transformProjectConfig(cs.Project(), msg), nil
		},
		MemoryDefault: func(project string) *prefix.Tree[string] {
			return transformProjectConfig(project, nil)
		},
	}
	return &Config{
		svcHandle,
		projectConfig.Register(reg),
	}
}

type serviceConfigData struct {
	prefixes *prefix.Tree[*ServiceEntry]
	global   *GlobalGroups
}

// Config holds parsed and transformed configs in memory, refreshed in the
// background.
type Config struct {
	svcHandle *cfgcache.RegisteredService[*serviceConfigData]
	prjHandle *cfgcache.RegisteredProjects[*prefix.Tree[string]]
}

// ServiceEntry holds the resolved service-wide settings from configpb.Prefix:
//   - Path is omitted (stored in the prefix.Tree structure).
//   - AllowWritersFromRegexp entries are compiled into *regexp.Regexp.
//   - EnableLegacyAclFallback is resolved to a bool (defaulting to true at root).
//   - DisableLegacyAclWrite is resolved to a bool (defaulting to false at root).
//
// Returned *ServiceEntry values (and nested Billing protos) are shared across
// lookups and must not be mutated by callers.
type ServiceEntry struct {
	OwningLuciProject                 string
	Billing                           *configpb.Prefix_Billing
	AllowWritersFromRegexp            []*regexp.Regexp
	ExemptFromVerifySoftwareArtifacts bool
	EnableLegacyAclFallback           bool
	DisableLegacyAclWrite             bool

	// hasEnableLegacyAclFallback tracks whether a prefixes.cfg entry set
	// EnableLegacyAclFallback explicitly (e.g. to false), without making
	// EnableLegacyAclFallback a `*bool`. Only used by the merge function in
	// `transformServiceConfig`.
	hasEnableLegacyAclFallback bool

	// hasDisableLegacyAclWrite allows us to track if a given prefixes.cfg
	// entry set DisableLegacyAclWrite explicitly.
	hasDisableLegacyAclWrite bool
}

// GlobalGroups holds the resolved service-wide global ACL groups from
// configpb.PrefixesConfigFile_GlobalACLs.
//
// These groups directly grant permissions via membership to allow global
// administrative actions. An empty string means that global group is disabled.
//
// Returned *GlobalGroups values are shared across lookups and must not be
// mutated by callers.
type GlobalGroups struct {
	AclViewerGroup      string
	ReaderGroup         string
	CleanerGroup        string
	PackageDeleterGroup string
	WriterGroup         string
}

// DefaultGlobalGroups returns a new [GlobalGroups] populated with the defaults
// used when fields in `global_acls` are unset.
func DefaultGlobalGroups() *GlobalGroups {
	return &GlobalGroups{
		AclViewerGroup:      "cipd-prefixes-viewers",
		ReaderGroup:         rpcacl.AdminGroup,
		CleanerGroup:        rpcacl.AdminGroup,
		PackageDeleterGroup: rpcacl.AdminGroup,
		WriterGroup:         rpcacl.AdminGroup,
	}
}

func protoToServiceEntry(prefix *configpb.Prefix, out *ServiceEntry) error {
	var allowedWriters []*regexp.Regexp
	if len(prefix.AllowWritersFromRegexp) > 0 {
		allowedWriters = make([]*regexp.Regexp, len(prefix.AllowWritersFromRegexp))
		for i, re := range prefix.AllowWritersFromRegexp {
			var err error
			allowedWriters[i], err = regexp.Compile(re)
			if err != nil {
				return errors.Fmt("failed to compile validated regexp: %w", err)
			}
		}
	}

	*out = ServiceEntry{
		OwningLuciProject:                 prefix.OwningLuciProject,
		Billing:                           prefix.Billing,
		ExemptFromVerifySoftwareArtifacts: prefix.ExemptFromVerifySoftwareArtifacts,
		AllowWritersFromRegexp:            allowedWriters,
		EnableLegacyAclFallback:           prefix.GetEnableLegacyAclFallback(),
		hasEnableLegacyAclFallback:        prefix.EnableLegacyAclFallback != nil,
		DisableLegacyAclWrite:             prefix.GetDisableLegacyAclWrite(),
		hasDisableLegacyAclWrite:          prefix.DisableLegacyAclWrite != nil,
	}
	return nil
}

// Entry holds the effective configuration pertaining to a given CIPD package
// path.
type Entry struct {
	// Global holds the service-wide global ACL groups.
	Global *GlobalGroups

	// Service holds the service-wide per-prefix settings which pertain to the
	// CIPD package path.
	Service *ServiceEntry

	// Realm is the project-defined realm which pertains to the CIPD package
	// path.
	//
	// Will be empty if there is no owning LUCI project.
	Realm string
}

// Lookup returns the effective configuration (both service-wide and
// project-specific) for `path`.
func (c *Config) Lookup(ctx context.Context, path string) (*Entry, error) {
	svcCfg, err := c.svcHandle.GetData(ctx)
	if err != nil {
		return nil, err
	}
	service := svcCfg.prefixes.Get(path)
	var realm string
	if service != nil && service.OwningLuciProject != "" {
		var projCfg *prefix.Tree[string]
		if projCfg, err = c.prjHandle.GetData(ctx, service.OwningLuciProject); err != nil {
			return nil, err
		}
		realm = projCfg.Get(path)
	}

	return &Entry{
		Global:  svcCfg.global,
		Service: service,
		Realm:   realm,
	}, nil
}

// Walk returns an iterator which walks over the combined Service and Project
// configs.
//
// Any `extraTrackers` are incorporated into the Walk as well, and will yield
// values accordingly during iteration.
//
// Note that all yielded [*Entry] are the same pointer - if you need to retain
// the entry between iterations, make a shallow clone of it.
func (c *Config) Walk(ctx context.Context, path string, extraTrackers ...prefix.GenericTrack) (iter.Seq2[string, *Entry], error) {
	// Create a snapshot of the service config tree and all relevant project
	// config trees.
	svcCfg, err := c.svcHandle.GetData(ctx)
	if err != nil {
		return nil, err
	}
	seenProjects := stringset.New(10)
	svcTrack := svcCfg.prefixes.Track()
	for range prefix.Walk(path, svcTrack) {
		if proj := svcTrack.Value().OwningLuciProject; proj != "" {
			seenProjects.Add(proj)
		}
	}
	// projTrees is map[string]*prefix.Tree[string], i.e.
	//
	//   project -> <prefix> -> global scope realm (as configured by `project`)
	//
	// NOTE: GetAllData returns the default value for ALL projects in
	// seenProjects, which means that even if `project` does not have `cipd.cfg`
	// *at all*, this will give back a tree with 'project:@root' as the root
	// node.
	projTrees, err := c.prjHandle.GetAllData(ctx, seenProjects.ToSlice())
	if err != nil {
		return nil, err
	}

	return func(yield func(string, *Entry) bool) {
		// We set up 2 tracks (service + project configs) plus whatever extra
		// trackers needed (usually `Tracker[bool]` if legacy ACL fallback is
		// potentially enabled).
		svcTrack := svcCfg.prefixes.Track()
		projTrack := prefix.NewTrack[string](nil)
		trackers := append([]prefix.GenericTrack{svcTrack, projTrack}, extraTrackers...)

		// We really don't need more than one of these, so just reuse the same one.
		entry := Entry{
			Global: svcCfg.global,
		}

		for path := range prefix.Walk(path, trackers...) {
			entry.Service = svcTrack.Value()
			// Always set the tree:
			//   * If `OwningLuciProject` is non-empty, this gets one of the trees
			//     from our GetAllData call above. In the event that this project had
			//     an empty/missing config file, this tree always returns the Value
			//     `{OwningLuciProject}:@root`.
			//   * If `OwningLuciProject` is empty, this sets the tree to `nil` which
			//     has the behavior of always returning the zero Value (i.e. "").
			//
			// [prefix.Track.SetTree] makes re-assignment of the same tree a fast
			// no-op, so this is very cheap in the case where OwningLuciProject did
			// not change when walking down the stack.
			projTrack.SetTree(projTrees[entry.Service.OwningLuciProject])
			entry.Realm = projTrack.Value()

			if !yield(path, &entry) {
				return
			}
		}
	}, nil
}

// validateServiceConfig validates correctness of the service config.
//
// Errors are reported through the validation.Context.
func validateServiceConfig(c *validation.Context, cfg *configpb.PrefixesConfigFile) {
	seen := stringset.New(len(cfg.Prefix))
	for idx, entry := range cfg.Prefix {
		c.Enter("prefix #%d %q", idx, entry.Path)
		pfx, err := common.ValidatePackagePrefix(entry.Path)
		if err != nil {
			c.Errorf("%s", err)
		} else if !seen.Add(pfx) {
			c.Errorf("this prefix was already configured")
		}
		if entry.OwningLuciProject != "" {
			if err := config.ValidateProjectName(entry.OwningLuciProject); err != nil {
				c.Errorf("invalid owning_luci_project %q: %s", entry.OwningLuciProject, err)
			}
		}
		if billing := entry.Billing; billing != nil {
			if billing.PercentOfCallsToBill < 0 || billing.PercentOfCallsToBill > 100 {
				c.Errorf("billing.percent_of_calls_to_bill should be within range [0, 100], got %d", billing.PercentOfCallsToBill)
			}
		}
		for _, re := range entry.AllowWritersFromRegexp {
			if _, err := regexp.Compile(re); err != nil {
				c.Errorf("invalid regexp for allowed writer: %s: %s", re, err)
			}
		}
		c.Exit()
	}

	if ga := cfg.GetGlobalAcls(); ga != nil {
		c.Enter("global_acls")
		checkGroup := func(field string, val *string) {
			if val != nil && *val != "" && !auth.IsValidGroupName(*val) {
				c.Errorf("invalid %s %q", field, *val)
			}
		}
		checkGroup("acl_viewer_group", ga.AclViewerGroup)
		checkGroup("reader_group", ga.ReaderGroup)
		checkGroup("cleaner_group", ga.CleanerGroup)
		checkGroup("package_deleter_group", ga.PackageDeleterGroup)
		checkGroup("writer_group", ga.WriterGroup)
		c.Exit()
	}
}

func transformServiceConfig(cfg *configpb.PrefixesConfigFile) (*serviceConfigData, error) {
	prefixes := cfg.GetPrefix()
	// Allocate all entries in a single allocation, for funsies.
	allEntries := make([]ServiceEntry, len(prefixes))
	for i, pfx := range prefixes {
		if err := protoToServiceEntry(pfx, &allEntries[i]); err != nil {
			return nil, err
		}
	}

	defaultRoot := &ServiceEntry{EnableLegacyAclFallback: true}
	tree := prefix.New(defaultRoot, len(prefixes), func(yield func(string, *ServiceEntry) bool) {
		for i, pfx := range prefixes {
			if !yield(pfx.GetPath(), &allEntries[i]) {
				return
			}
		}
	}, func(parent, child *ServiceEntry) *ServiceEntry {
		child.OwningLuciProject = cmp.Or(child.OwningLuciProject, parent.OwningLuciProject)
		child.Billing = cmp.Or(child.Billing, parent.Billing)
		child.AllowWritersFromRegexp = append(child.AllowWritersFromRegexp, parent.AllowWritersFromRegexp...)
		child.ExemptFromVerifySoftwareArtifacts = cmp.Or(child.ExemptFromVerifySoftwareArtifacts, parent.ExemptFromVerifySoftwareArtifacts)
		if !child.hasEnableLegacyAclFallback {
			child.EnableLegacyAclFallback = parent.EnableLegacyAclFallback
		}
		if !child.hasDisableLegacyAclWrite {
			child.DisableLegacyAclWrite = parent.DisableLegacyAclWrite
		}
		return child
	})

	ret := &serviceConfigData{
		prefixes: tree,
		global:   DefaultGlobalGroups(),
	}
	if ga := cfg.GetGlobalAcls(); ga != nil {
		apply := func(outVal, inVal *string) {
			if inVal != nil {
				*outVal = *inVal
			}
		}

		apply(&ret.global.AclViewerGroup, ga.AclViewerGroup)
		apply(&ret.global.ReaderGroup, ga.ReaderGroup)
		apply(&ret.global.CleanerGroup, ga.CleanerGroup)
		apply(&ret.global.PackageDeleterGroup, ga.PackageDeleterGroup)
		apply(&ret.global.WriterGroup, ga.WriterGroup)
	}

	return ret, nil
}

// validateProjectConfig validates correctness of the project config.
//
// Errors are reported through the validation.Context.
func validateProjectConfig(c *validation.Context, cfg *configpb.ProjectConfigFile, svcTree *prefix.Tree[*ServiceEntry], project string) {
	seen := stringset.New(len(cfg.Prefixes))
	for idx, entry := range cfg.Prefixes {
		c.Enter("prefix #%d %q", idx, entry.Path)
		pfx, err := common.ValidatePackagePrefix(entry.Path)
		if err != nil {
			c.Errorf("%s", err)
		} else {
			if !seen.Add(pfx) {
				c.Errorf("this prefix was already configured")
			}
			if svcEntry := svcTree.Get(entry.Path); svcEntry != nil {
				if svcEntry.OwningLuciProject != project {
					c.Warningf("not owned by project %q via global prefixes.cfg", project)
				}
			}
		}
		if err := realms.ValidateRealmName(entry.Realm, realms.ProjectScope); err != nil {
			c.Errorf("invalid project realm %q: %s", entry.Realm, err)
		}
		c.Exit()
	}
}

func transformProjectConfig(project string, cfg *configpb.ProjectConfigFile) *prefix.Tree[string] {
	return prefix.New(realms.Join(project, "@root"), len(cfg.GetPrefixes()), func(yield func(string, string) bool) {
		for _, entry := range cfg.GetPrefixes() {
			if !yield(entry.GetPath(), realms.Join(project, entry.GetRealm())) {
				return
			}
		}
	}, nil)
}
