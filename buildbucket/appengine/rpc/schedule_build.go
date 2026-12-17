// Copyright 2020 The LUCI Authors.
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
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"

	cipdcommon "go.chromium.org/luci/cipd/common"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/data/rand/mathrand"
	"go.chromium.org/luci/common/data/sortby"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/data/strpair"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/gae/service/info"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/caching"

	bb "go.chromium.org/luci/buildbucket"
	"go.chromium.org/luci/buildbucket/appengine/common"
	"go.chromium.org/luci/buildbucket/appengine/internal/clients"
	"go.chromium.org/luci/buildbucket/appengine/internal/config"
	"go.chromium.org/luci/buildbucket/appengine/internal/perm"
	"go.chromium.org/luci/buildbucket/appengine/model"
	"go.chromium.org/luci/buildbucket/bbperms"
	pb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/buildbucket/protoutil"
)

const (
	// maxGerritChanges is the maximum number of Gerrit changes of a build.
	//
	// A build has a "buildset" tag for each of its Gerrit changes, and Swarming
	// doesn't accept tasks with more than 256 tags.
	maxGerritChanges = 256

	// maxGerritProjectLen is the maximum length of GerritChange.project, in
	// bytes.
	maxGerritProjectLen = 1024

	// maxRequestedPropertiesSize is the maximum size of the properties in a
	// ScheduleBuild request, in bytes of their binary encoding.
	//
	// The properties of a request are stored with the build twice: merged into
	// input.properties, and as is in infra.buildbucket.requested_properties.
	// Both are returned by read RPCs, e.g. for every build on a page of
	// SearchBuilds, so their size has to be bounded.
	//
	// This doesn't apply to the properties a builder defines in its config, nor
	// to the properties copied from a template build. It doesn't apply to
	// CreateBuild either, whose callers give the whole build, including its
	// input.properties.
	//
	// BuildInputProperties and BuildInfra are currently stored uncompressed in
	// Datastore (1 MiB entity limit), so 1 MiB won't reject any request that
	// succeeds today while returning InvalidArgument cleanly and keeping a cap
	// in place if those entities are ever compressed or chunked.
	maxRequestedPropertiesSize = 1024 * 1024
)

// Allow hostnames permitted by
// https://www.rfc-editor.org/rfc/rfc1123#page-13. (Note that
// the 255 character limit must be seperately applied.)
var hostnameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]+(\.[a-z0-9-]+)*$`)

// internalRequestIDPrefix is a prefix of auto-generated request_id's.
//
// Such request IDs are not allowed to be passed externally to ScheduleBuild or
// CreateBuild.
const internalRequestIDPrefix = "__bb__:"

var errInvalidPropertyOverride = errors.New("invalid property override")

// validateExpirationDuration validates the given expiration duration.
func validateExpirationDuration(d *durationpb.Duration) error {
	switch {
	case d.GetNanos() != 0:
		return errors.New("nanos must not be specified")
	case d.GetSeconds() < 0:
		return errors.New("seconds must not be negative")
	case d.GetSeconds()%60 != 0:
		return errors.New("seconds must be a multiple of 60")
	default:
		return nil
	}
}

// validateRequestedDimension validates the requested dimension.
func validateRequestedDimension(dim *pb.RequestedDimension) error {
	var err error
	switch {
	case teeErr(validateDimension(dim, true), &err) != nil:
		return err
	case dim.Key == "caches":
		return errors.New("key: caches may only be specified in builder configs (cr-buildbucket.cfg)")
	case dim.Key == "pool":
		return errors.New("key: pool may only be specified in builder configs (cr-buildbucket.cfg)")
	default:
		return nil
	}
}

// validateRequestedDimensions validates the requested dimensions.
func validateRequestedDimensions(dims []*pb.RequestedDimension) error {
	// A dim.key set which contains non-empty dim.value
	nonEmpty := stringset.New(len(dims))
	// A dim.key set which contains empty dim.value
	empty := stringset.New(len(dims))
	for i, dim := range dims {
		if err := validateRequestedDimension(dim); err != nil {
			return errors.Fmt("[%d]: %w", i, err)
		}

		if dim.GetValue() == "" {
			if nonEmpty.Has(dim.Key) {
				return errors.Fmt("contain both empty and non-empty value for the same key - %q", dim.Key)
			}
			empty.Add(dim.Key)
		} else {
			if empty.Has(dim.Key) {
				return errors.Fmt("contain both empty and non-empty value for the same key - %q", dim.Key)
			}
			nonEmpty.Add(dim.Key)
		}
	}
	return nil
}

// validateExecutable validates the given executable.
func validateExecutable(exe *pb.Executable) error {
	var err error
	switch {
	case exe.GetCipdPackage() != "":
		return errors.New("cipd_package must not be specified")
	case exe.GetCipdVersion() != "" && teeErr(cipdcommon.ValidateInstanceVersion(exe.CipdVersion), &err) != nil:
		return errors.Fmt("cipd_version: %w", err)
	default:
		return nil
	}
}

// validateGerritChange validates a given gerrit change.
func validateGerritChange(ch *pb.GerritChange) error {
	switch {
	case ch.GetChange() == 0:
		return errors.New("change must be specified")
	case ch.Host == "":
		return errors.New("host must be specified")
	case !hostnameRE.MatchString(ch.Host):
		return errors.Fmt("host does not match pattern %q", hostnameRE)
	case len(ch.Host) > 255:
		return errors.New("host must not exceed 255 characters")
	case ch.Patchset == 0:
		return errors.New("patchset must be specified")
	case ch.Project == "":
		return errors.New("project must be specified")
	case len(ch.Project) > maxGerritProjectLen:
		return errors.Fmt("project must not exceed %d bytes", maxGerritProjectLen)
	default:
		return nil
	}
}

// validateGerritChanges validates the given gerrit changes.
func validateGerritChanges(changes []*pb.GerritChange) error {
	if len(changes) > maxGerritChanges {
		return errors.Fmt("must not have more than %d changes", maxGerritChanges)
	}
	for i, ch := range changes {
		if err := validateGerritChange(ch); err != nil {
			return errors.Fmt("[%d]: %w", i, err)
		}
	}
	return nil
}

// validateNotificationConfig validates the given notification config.
func validateNotificationConfig(ctx context.Context, n *pb.NotificationConfig) error {
	switch {
	case n.GetPubsubTopic() == "":
		return errors.New("pubsub_topic must be specified")
	case len(n.UserData) > 4096:
		return errors.New("user_data cannot exceed 4096 bytes")
	}

	// Validate the topic exists and Buildbucket has the publishing permission.
	cloudProj, topicID, err := clients.ValidatePubSubTopicName(n.PubsubTopic)
	if err != nil {
		return errors.Fmt("invalid pubsub_topic %s: %w", n.PubsubTopic, err)
	}

	// Check the global cache first to reduce calls to the actual IAM api.
	cache := caching.GlobalCache(ctx, "has_perm_on_pubsub_callback_topic")
	if cache == nil {
		logging.Warningf(ctx, "global has_perm_on_pubsub_callback_topic cache is not found")
	}
	switch hasPerm, err := cache.Get(ctx, n.PubsubTopic); {
	case err == caching.ErrCacheMiss:
	case err != nil:
		logging.Warningf(ctx, "failed to check %s from the global cache", n.PubsubTopic)
	case hasPerm != nil:
		return nil
	}

	// Check perm via the IAM api and save into the cache iff BB has the access on
	// that topic. Why not also caching the bad result? Because users will usually
	// correct the permission once they receive the bad response and retry again.
	// Caching the bad result means we have to figure out a way to invalidate the
	// cached item before it expires.
	client, err := clients.NewPubsubClient(ctx, cloudProj, "")
	if err != nil {
		return errors.Fmt("failed to create a pubsub client: %w", err)
	}
	topic := client.Topic(topicID)
	switch perms, err := topic.IAM().TestPermissions(ctx, []string{"pubsub.topics.publish"}); {
	case err != nil:
		return errors.Fmt("failed to check existence for topic %s: %w", topic, err)
	case len(perms) < 1:
		return errors.Fmt("%s@appspot.gserviceaccount.com account doesn't have the 'pubsub.topics.publish' or 'pubsub.topics.get' permission for %s", info.AppID(ctx), topic)
	default:
		if err := cache.Set(ctx, n.PubsubTopic, []byte{1}, 10*time.Hour); err != nil {
			logging.Warningf(ctx, "failed to save into has_perm_on_pubsub_callback_topic cache for %s", n.PubsubTopic)
		}
	}
	return nil
}

// prohibitedProperties is used to prohibit properties from being set (see
// validateProperties). Contains slices of path components forming a prohibited
// path. For example, to prohibit a property "a.b", add an element ["a", "b"].
var prohibitedProperties = [][]string{
	{"$recipe_engine/buildbucket"},
	{"$recipe_engine/runtime", "is_experimental"},
	{"$recipe_engine/runtime", "is_luci"},
	{"$recipe_engine/step"},
	{"branch"},
	{"buildbucket"},
	{"buildername"},
	{"repository"},
}

// structContains returns whether the struct contains a value at the given path.
// An empty slice of path components always returns true.
func structContains(s *structpb.Struct, path []string) bool {
	for _, p := range path {
		v, ok := s.GetFields()[p]
		if !ok {
			return false
		}
		s = v.GetStructValue()
	}
	return true
}

// validateProperties validates the given properties.
func validateProperties(p *structpb.Struct) error {
	for _, path := range prohibitedProperties {
		if structContains(p, path) {
			return errors.Fmt("%q must not be specified", strings.Join(path, "."))
		}
	}
	return nil
}

// validateRequestedProperties validates properties of a ScheduleBuild request.
func validateRequestedProperties(p *structpb.Struct) error {
	if size := proto.Size(p); size > maxRequestedPropertiesSize {
		return errors.Fmt("too big to accept (%d > %d bytes)", size, maxRequestedPropertiesSize)
	}
	return validateProperties(p)
}

// validateRequestID validates request_id format.
//
// If allowInternal is false, will reject request_ids that start with some
// reserved prefix. This prefix is used by auto-generated request IDs used
// internally in Turbo CI stage implementation. They are not allowed to be
// passed to CreateBuild/ScheduleBuild.
func validateRequestID(reqID string, allowInternal bool) error {
	if strings.Contains(reqID, "/") {
		return errors.New("request_id cannot contain '/'")
	}
	if !allowInternal && strings.HasPrefix(reqID, internalRequestIDPrefix) {
		return errors.Fmt("request_id prefix %q is reserved for internal use", internalRequestIDPrefix)
	}
	return nil
}

// validateSchedule validates the given request.
func validateSchedule(ctx context.Context, req *pb.ScheduleBuildRequest, wellKnownExperiments stringset.Set, parent *model.Build) error {
	var err error
	switch {
	case req.GetBuilder() == nil && req.GetTemplateBuildId() == 0:
		return errors.New("builder or template_build_id is required")
	case req.Builder != nil && teeErr(protoutil.ValidateRequiredBuilderID(req.Builder), &err) != nil:
		return errors.Fmt("builder: %w", err)
	case teeErr(validateRequestedDimensions(req.Dimensions), &err) != nil:
		return errors.Fmt("dimensions: %w", err)
	case teeErr(validateExecutable(req.Exe), &err) != nil:
		return errors.Fmt("exe: %w", err)
	case teeErr(validateGerritChanges(req.GerritChanges), &err) != nil:
		return errors.Fmt("gerrit_changes: %w", err)
	case req.GitilesCommit != nil && teeErr(validateCommitWithRef(req.GitilesCommit), &err) != nil:
		return errors.Fmt("gitiles_commit: %w", err)
	case req.Notify != nil && teeErr(validateNotificationConfig(ctx, req.Notify), &err) != nil:
		return errors.Fmt("notify: %w", err)
	case req.Priority < 0 || req.Priority > 255:
		return errors.New("priority must be in [0, 255]")
	case req.Properties != nil && teeErr(validateRequestedProperties(req.Properties), &err) != nil:
		return errors.Fmt("properties: %w", err)
	case parent == nil && req.CanOutliveParent != pb.Trinary_UNSET:
		return errors.New("can_outlive_parent is specified without parent")
	case teeErr(validateTags(req.Tags, TagNew), &err) != nil:
		return errors.Fmt("tags: %w", err)
	}

	for expName := range req.Experiments {
		if err := config.ValidateExperimentName(expName, wellKnownExperiments); err != nil {
			return errors.Fmt("experiment %q: %w", expName, err)
		}
	}

	// TODO(crbug/1042991): Validate Properties.
	return nil
}

// templateBuildMask enumerates properties to read from template builds. See
// scheduleRequestFromTemplate.
var templateBuildMask = model.HardcodedBuildMask(
	"builder",
	"critical",
	"exe",
	"infra.buildbucket.requested_dimensions",
	"infra.swarming.priority",
	"input.experimental",
	"input.gerrit_changes",
	"input.gitiles_commit",
	"input.properties",
	"tags",
)

func scheduleRequestFromBuildID(ctx context.Context, bID int64, isRetry bool) (*pb.ScheduleBuildRequest, error) {
	bld, err := common.GetBuild(ctx, bID)
	if err != nil {
		return nil, err
	}
	if err := perm.HasInBuilder(ctx, bbperms.BuildsGet, bld.Proto.Builder); err != nil {
		return nil, err
	}

	b := bld.ToSimpleBuildProto(ctx)

	if isRetry && b.Retriable == pb.Trinary_NO {
		return nil, appstatus.BadRequest(errors.Fmt("build %d is not retriable", bld.ID))
	}

	if err := model.LoadBuildDetails(ctx, templateBuildMask, nil, b); err != nil {
		return nil, err
	}

	ret := &pb.ScheduleBuildRequest{
		Builder:       b.Builder,
		Critical:      b.Critical,
		Exe:           b.Exe,
		GerritChanges: b.Input.GerritChanges,
		GitilesCommit: b.Input.GitilesCommit,
		Properties:    b.Input.Properties,
		Tags:          b.Tags,
		Dimensions:    b.Infra.GetBuildbucket().GetRequestedDimensions(),
		Priority:      b.Infra.GetSwarming().GetPriority(),
		Retriable:     b.Retriable,
	}

	ret.Experiments = make(map[string]bool, len(bld.Experiments))
	bld.IterExperiments(func(enabled bool, exp string) bool {
		ret.Experiments[exp] = enabled
		return true
	})
	return ret, nil
}

// scheduleRequestFromTemplate returns a request with fields populated by the
// given template_build_id if there is one. Fields set in the request override
// fields populated from the template. Does not modify the incoming request.
func scheduleRequestFromTemplate(ctx context.Context, req *pb.ScheduleBuildRequest) (*pb.ScheduleBuildRequest, error) {
	if req.GetTemplateBuildId() == 0 {
		return req, nil
	}

	ret, err := scheduleRequestFromBuildID(ctx, req.TemplateBuildId, true)
	if err != nil {
		return nil, err
	}

	// proto.Merge concatenates repeated fields. Here the desired behavior is replacement,
	// so clear slices from the return value before merging, if specified in the request.
	if req.Exe != nil {
		ret.Exe = nil
	}
	if len(req.GerritChanges) > 0 {
		ret.GerritChanges = nil
	}
	if req.Properties != nil {
		ret.Properties = nil
	}
	if len(req.Tags) > 0 {
		ret.Tags = nil
	}
	if len(req.Dimensions) > 0 {
		ret.Dimensions = nil
	}
	proto.Merge(ret, req)
	ret.TemplateBuildId = 0

	return ret, nil
}

// buildersWithMCB collects statically configured builders with
// `max_concurrent_builds` feature enabled.
//
// Note: this totally ignores shadow buckets, since `cfg` here contains
// builder configs before shadow bucket adjustments. As a result builds in
// shadow buckets will not be subjected to `max_concurrent_builds` limit.
//
// This also excludes dynamic builders: they won't have `max_concurrent_builds`
// limit either, even if their template config says they should
// (PushPendingBuildTask and other related machinery expects *model.Builder
// entities to exist, it doesn't work with dynamic builders).
func buildersWithMCB(cfg map[string]*pb.BuilderConfig) stringset.Set {
	ids := stringset.New(0)
	for builderID, builderCfg := range cfg {
		if builderCfg.GetMaxConcurrentBuilds() > 0 {
			ids.Add(builderID)
		}
	}
	return ids
}

// builderMatches returns whether or not the given builder matches the given
// predicate. A match occurs if any regex matches and none of the exclusions
// rule the builder out. If there are no regexes, a match always occurs unless
// an exclusion rules the builder out. The predicate must be validated.
func builderMatches(builder string, pred *pb.BuilderPredicate) bool {
	// TODO(crbug/1042991): Cache compiled regexes (possibly in internal/config package).
	for _, r := range pred.GetRegexExclude() {
		if m, err := regexp.MatchString(fmt.Sprintf("^%s$", r), builder); err == nil && m {
			return false
		}
	}

	if len(pred.GetRegex()) == 0 {
		return true
	}
	for _, r := range pred.Regex {
		if m, err := regexp.MatchString(fmt.Sprintf("^%s$", r), builder); err == nil && m {
			return true
		}
	}
	return false
}

// experimentsMatch returns whether or not the given experimentSet matches the
// given includeOnExperiment or omitOnExperiment.
func experimentsMatch(experimentSet stringset.Set, includeOnExperiment, omitOnExperiment []string) bool {
	for _, e := range omitOnExperiment {
		if experimentSet.Has(e) {
			return false
		}
	}

	if len(includeOnExperiment) > 0 {
		include := false

		for _, e := range includeOnExperiment {
			if experimentSet.Has(e) {
				include = true
				break
			}
		}

		if !include {
			return false
		}
	}

	return true
}

// setDimensions computes the dimensions from the given request and builder
// config, setting them in the proto. Mutates the given *pb.Build.
// build.Infra.Backend must be set (see setInfra).
func setDimensions(req *pb.ScheduleBuildRequest, cfg *pb.BuilderConfig, build *pb.Build) {
	// Requested dimensions override dimensions specified in the builder config by wiping out all
	// same-key dimensions (regardless of expiration time) in the builder config.
	//
	// For example:
	// Case 1:
	// Request contains: ("key", "value 1", 60), ("key", "value 2", 120)
	// Config contains: ("key", "value 3", 180), ("key", "value 2", 240)
	//
	// Then the result is:
	// ("key", "value 1", 60), ("key", "value 2", 120)
	// Even though the expiration times didn't conflict and theoretically could have been merged.
	//
	// Case 2:
	// Request contains: ("key", "")
	// Config contains: ("key", "value 3", 180), ("key", "value 2", 240)
	//
	// Then all dimensions(Key == "key") are excluded.

	// If the config contains any reference to the builder dimension, ignore its auto builder dimension setting.
	seenBuilder := false

	// key -> slice of dimensions (key, value, expiration) with matching keys.
	dims := make(map[string][]*pb.RequestedDimension)

	// cfg.Dimensions is a slice of strings. Each string has already been validated to match either
	// <key>:<value> or <exp>:<key>:<value>, where <exp> is an int64 expiration time, <key> is a
	// non-empty string which can't be parsed as int64, and <value> is a string which may be empty.
	// <key>:<value> is shorthand for 0:<key>:<value>. An empty <value> means the dimension should be excluded.
	for _, d := range cfg.GetDimensions() {
		exp, k, v := config.ParseDimension(d)
		if k == "builder" {
			seenBuilder = true
		}
		if v == "" {
			// Omit empty <value>.
			continue
		}
		dim := &pb.RequestedDimension{
			Key:   k,
			Value: v,
		}
		if exp > 0 {
			dim.Expiration = &durationpb.Duration{
				Seconds: exp,
			}
		}
		dims[k] = append(dims[k], dim)
	}

	if cfg.GetAutoBuilderDimension() == pb.Toggle_YES && !seenBuilder {
		dims["builder"] = []*pb.RequestedDimension{
			{
				Key:   "builder",
				Value: cfg.GetName(),
			},
		}
	}

	// key -> slice of dimensions (key, value, expiration) with matching keys.
	reqDims := make(map[string][]*pb.RequestedDimension, len(cfg.GetDimensions()))
	for _, d := range req.GetDimensions() {
		if d.GetValue() == "" {
			// Exclude same-key dimensions in the builder config if the dimension
			// value in the request is empty.
			delete(dims, d.Key)
			continue
		}
		reqDims[d.Key] = append(reqDims[d.Key], d)
	}
	for k, d := range reqDims {
		dims[k] = d
	}

	taskDims := make([]*pb.RequestedDimension, 0, len(reqDims))
	for _, d := range dims {
		taskDims = append(taskDims, d...)
	}
	sortRequestedDimension(taskDims)
	build.Infra.Backend.TaskDimensions = taskDims
}

func sortRequestedDimension(dims []*pb.RequestedDimension) {
	sort.Slice(dims, sortby.Chain{
		// Sort by key then expiration.
		func(i, j int) bool { return dims[i].Key < dims[j].Key },
		func(i, j int) bool { return dims[i].Expiration.GetSeconds() < dims[j].Expiration.GetSeconds() },
	}.Use)
}

// setExecutable computes the executable from the given request and builder
// config, setting it in the proto. Mutates the given *pb.Build.
func setExecutable(req *pb.ScheduleBuildRequest, cfg *pb.BuilderConfig, build *pb.Build) {
	build.Exe = cfg.GetExe()
	if build.Exe == nil {
		build.Exe = &pb.Executable{}
	}

	if cfg.GetRecipe() != nil {
		build.Exe.CipdPackage = cfg.Recipe.CipdPackage
		build.Exe.CipdVersion = cfg.Recipe.CipdVersion
		if build.Exe.CipdVersion == "" {
			build.Exe.CipdVersion = "refs/heads/master"
		}
	}

	// The request has highest precedence, but may only override CIPD version.
	if req.GetExe().GetCipdVersion() != "" {
		build.Exe.CipdVersion = req.Exe.CipdVersion
	}
}

// activeGlobalExpsForBuilder filters the global experiments, returning the
// experiments that apply to this builder, as well as experiments which are
// ignored.
//
// If experiments are known, but don't apply to the builder, then they're
// returned in a form where their DefaultValue and MinimumValue are 0.
//
// Ignored experiments are global experiments which no longer do anything,
// and should be removed from the build (even if specified via
// ScheduleBuildRequest).
func activeGlobalExpsForBuilder(build *pb.Build, globalCfg *pb.SettingsCfg) (active []*pb.ExperimentSettings_Experiment, ignored stringset.Set) {
	exps := globalCfg.GetExperiment().GetExperiments()
	if len(exps) == 0 {
		return nil, nil
	}

	active = make([]*pb.ExperimentSettings_Experiment, 0, len(exps))
	ignored = stringset.New(0)

	bid := protoutil.FormatBuilderID(build.Builder)
	for _, exp := range exps {
		if exp.Inactive {
			ignored.Add(exp.Name)
			continue
		}
		if !builderMatches(bid, exp.Builders) {
			exp = proto.Clone(exp).(*pb.ExperimentSettings_Experiment)
			exp.DefaultValue = 0
			exp.MinimumValue = 0
		}
		active = append(active, exp)
	}

	return
}

// setExperiments computes the experiments from the given request, builder and
// global config, setting them in the proto. Mutates the given *pb.Build.
// build.Infra.Buildbucket, build.Input and build.Exe must not be nil (see
// setInfra, setInput and setExecutable respectively). The request must not set
// legacy experiment values (see normalizeSchedule).
func setExperiments(ctx context.Context, req *pb.ScheduleBuildRequest, cfg *pb.BuilderConfig, globalCfg *pb.SettingsCfg, build *pb.Build, params *scheduleBuildsParams) {
	globalExps, ignoredExps := activeGlobalExpsForBuilder(build, globalCfg)

	// Set up the dice-rolling apparatus
	exps := make(map[string]int32, len(cfg.GetExperiments())+len(globalExps))
	er := make(map[string]pb.BuildInfra_Buildbucket_ExperimentReason, len(exps))

	// 1. Populate with defaults
	for _, exp := range globalExps {
		exps[exp.Name] = exp.DefaultValue
		er[exp.Name] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_DEFAULT
	}
	// 2. Overwrite with builder config
	for name, value := range cfg.GetExperiments() {
		er[name] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_BUILDER_CONFIG
		exps[name] = value
	}
	// 3. Overwrite with minimum global experiment values
	for _, exp := range globalExps {
		if exp.MinimumValue > exps[exp.Name] {
			er[exp.Name] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_MINIMUM
			exps[exp.Name] = exp.MinimumValue
		}
	}
	// 4. Explicit requests have highest precedence
	for name, enabled := range req.GetExperiments() {
		er[name] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
		if enabled {
			exps[name] = 100
		} else {
			exps[name] = 0
		}
	}
	// 5. Set Turbo CI experiment for build created by RunStage
	if params != nil && params.TurboCIHost != "" {
		exps[bb.ExperimentRunInTurboCI] = 100
		er[bb.ExperimentRunInTurboCI] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_TURBO_CI
	}

	// 6. Remove all inactive global experiments
	ignoredExps.Iter(func(expName string) bool {
		if _, ok := exps[expName]; ok {
			er[expName] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_INACTIVE
			delete(exps, expName)
		}
		return true
	})

	selections := make(map[string]bool, len(exps))

	// Finally, roll the dice. We order `exps` here for test determinisim.
	expNames := make([]string, 0, len(exps))
	for exp := range exps {
		expNames = append(expNames, exp)
	}
	sort.Strings(expNames)
	for _, exp := range expNames {
		pct := exps[exp]
		switch {
		case pct >= 100:
			selections[exp] = true
		case pct <= 0:
			selections[exp] = false
		default:
			selections[exp] = mathrand.Int31n(ctx, 100) < pct
		}
	}

	// For now, continue to set legacy field values from the experiments.
	build.Canary = selections[bb.ExperimentBBCanarySoftware]
	build.Input.Experimental = selections[bb.ExperimentNonProduction]

	// Set experimental values.
	if len(build.Exe.Cmd) > 0 {
		// If the user explicitly set Exe, that counts as a builder
		// configuration.
		er[bb.ExperimentBBAgent] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_BUILDER_CONFIG

		// If they explicitly picked recipes, this experiment is false.
		// If they explicitly picked luciexe, this experiment is true
		selections[bb.ExperimentBBAgent] = build.Exe.Cmd[0] != "recipes"
	} else if selections[bb.ExperimentBBAgent] {
		// User didn't explicitly set Exe, bbagent was selected
		build.Exe.Cmd = []string{"luciexe"}
	} else {
		// User didn't explicitly set Exe, bbagent was not selected
		build.Exe.Cmd = []string{"recipes"}
	}

	for exp, en := range selections {
		if !en {
			continue
		}
		build.Input.Experiments = append(build.Input.Experiments, exp)
	}
	sort.Strings(build.Input.Experiments)

	if len(er) > 0 {
		build.Infra.Buildbucket.ExperimentReasons = er
	}

	return
}

// defBuilderCacheTimeout is the default value for WaitForWarmCache in the
// builder cache entry.
var defBuilderCacheTimeout = durationpb.New(4 * time.Minute)

// builderCacheToCommonCache returns the equivalent
// *pb.CacheEntry for the given *pb.BuilderConfig_CacheEntry.
func builderCacheToCommonCache(cache *pb.BuilderConfig_CacheEntry) *pb.CacheEntry {
	if cache == nil {
		return nil
	}
	commonCache := &pb.CacheEntry{
		EnvVar: cache.GetEnvVar(),
		Name:   cache.GetName(),
		Path:   cache.GetPath(),
	}
	if commonCache.Name == "" {
		commonCache.Name = commonCache.Path
	}
	if cache.WaitForWarmCacheSecs > 0 {
		commonCache.WaitForWarmCache = &durationpb.Duration{
			Seconds: int64(cache.WaitForWarmCacheSecs),
		}
	}
	return commonCache
}

// setInfra computes the infra values from the given request and builder config,
// setting them in the proto. Mutates the given *pb.Build. build.Builder must be
// set. Does not set build.Infra.Logdog.Prefix, which can only be determined at
// creation time.
func setInfra(ctx context.Context, req *pb.ScheduleBuildRequest, cfg *pb.BuilderConfig, build *pb.Build, globalCfg *pb.SettingsCfg) {
	appID := info.AppID(ctx) // e.g. cr-buildbucket
	build.Infra = &pb.BuildInfra{
		Bbagent: &pb.BuildInfra_BBAgent{
			CacheDir:    "cache",
			PayloadPath: "kitchen-checkout",
		},
		Buildbucket: &pb.BuildInfra_Buildbucket{
			Hostname:               fmt.Sprintf("%s.appspot.com", appID),
			RequestedDimensions:    req.GetDimensions(),
			RequestedProperties:    req.GetProperties(),
			KnownPublicGerritHosts: globalCfg.GetKnownPublicGerritHosts(),
			BuildNumber:            cfg.GetBuildNumbers() == pb.Toggle_YES,
		},
		Logdog: &pb.BuildInfra_LogDog{
			Hostname: globalCfg.GetLogdog().GetHostname(),
			Project:  build.Builder.GetProject(),
		},
		Resultdb: &pb.BuildInfra_ResultDB{
			Hostname:  globalCfg.GetResultdb().GetHostname(),
			Enable:    cfg.GetResultdb().GetEnable(),
			BqExports: cfg.GetResultdb().GetBqExports(),
		},
	}
	if cfg.GetRecipe() != nil {
		build.Infra.Recipe = &pb.BuildInfra_Recipe{
			CipdPackage: cfg.Recipe.CipdPackage,
			Name:        cfg.Recipe.Name,
		}
	}
}

func SetInfraBackend(ctx context.Context, req *pb.ScheduleBuildRequest, cfg *pb.BuilderConfig, build *pb.Build, globalCfg *pb.SettingsCfg) error {
	experiments := stringset.NewFromSlice(build.GetInput().GetExperiments()...)

	// Need to configure build.Infra for a backend.
	backendAltExpIsTrue := experiments.Has(bb.ExperimentBackendAlt)
	var backendCfg *pb.BuilderConfig_Backend
	switch {
	case backendAltExpIsTrue && cfg.GetBackendAlt() != nil:
		backendCfg = cfg.GetBackendAlt()
	case cfg.GetBackend() != nil:
		backendCfg = cfg.GetBackend()
	default:
		backendCfg = deriveBackendCfgFromSwarming(cfg, globalCfg)
		if backendCfg == nil {
			return appstatus.BadRequest(errors.Fmt("swarming_host %q is not in global config swarming_backends", cfg.GetSwarmingHost()))
		}
	}

	config := &structpb.Struct{}
	if backendCfg.GetConfigJson() != "" { // bypass empty config_json
		err := json.Unmarshal([]byte(backendCfg.ConfigJson), config)
		if err != nil {
			logging.Warningf(ctx, err.Error())
		}
	}
	if config.GetFields() == nil {
		config.Fields = make(map[string]*structpb.Value)
	}

	if config.Fields["service_account"].GetStringValue() == "" && cfg.GetServiceAccount() != "" {
		config.Fields["service_account"] = structpb.NewStringValue(cfg.GetServiceAccount())
	}

	// constructing common TaskBackend task fields
	priority := int32(cfg.GetPriority())
	if priority == 0 {
		priority = 30
	}
	if req.GetPriority() > 0 {
		priority = req.Priority
	}

	// Request > experimental > proto precedence.
	if experiments.Has(bb.ExperimentNonProduction) && req.GetPriority() == 0 {
		priority = 255
	}

	// If request has a priority, use that
	// else if backend config_json did not have a priority
	// we use the builder one (or value 30 if builder was not set)
	if config.Fields["priority"].GetNumberValue() == 0 || req.GetPriority() > 0 {
		config.Fields["priority"] = structpb.NewNumberValue(float64(priority))
	}
	hostname, err := clients.GetBackendHost(backendCfg.GetTarget(), globalCfg)
	if err != nil {
		logging.Warningf(ctx, err.Error())
	}

	if build.WaitForCapacity {
		config.Fields["wait_for_capacity"] = structpb.NewBoolValue(true)
	}

	globalCaches := globalCfg.GetSwarming().GetGlobalCaches()
	taskCaches := make([]*pb.CacheEntry, len(cfg.GetCaches()), len(cfg.GetCaches())+len(globalCaches))
	names := stringset.New(len(cfg.GetCaches()))
	paths := stringset.New(len(cfg.GetCaches()))
	for i, c := range cfg.GetCaches() {
		taskCaches[i] = builderCacheToCommonCache(c)
		names.Add(taskCaches[i].Name)
		paths.Add(taskCaches[i].Path)
	}
	// Requested caches have precedence over global caches.
	// Apply global caches whose names and paths weren't overridden.
	for _, c := range globalCaches {
		if !names.Has(c.GetName()) && !paths.Has(c.GetPath()) {
			taskCaches = append(taskCaches, builderCacheToCommonCache(c))
		}
	}

	if !paths.Has("builder") {
		taskCaches = append(taskCaches, &pb.CacheEntry{
			Name:             fmt.Sprintf("builder_%x_v2", sha256.Sum256([]byte(protoutil.FormatBuilderID(build.Builder)))),
			Path:             "builder",
			WaitForWarmCache: defBuilderCacheTimeout,
		})
	}

	sort.Slice(taskCaches, func(i, j int) bool {
		return taskCaches[i].Path < taskCaches[j].Path
	})

	for _, c := range taskCaches {
		c.Path = fmt.Sprintf("%s/%s", build.Infra.Bbagent.CacheDir, c.Path)
	}

	build.Infra.Backend = &pb.BuildInfra_Backend{
		Caches: taskCaches,
		Config: config,
		Task: &pb.Task{
			Id: &pb.TaskID{
				Target: backendCfg.GetTarget(),
			},
			UpdateId: 0,
		},
		Hostname: hostname,
	}

	setDimensions(req, cfg, build)
	return nil
}

func deriveBackendCfgFromSwarming(cfg *pb.BuilderConfig, globalCfg *pb.SettingsCfg) *pb.BuilderConfig_Backend {
	target := globalCfg.GetSwarmingBackends()[cfg.GetSwarmingHost()]
	if target == "" {
		return nil
	}

	return &pb.BuilderConfig_Backend{
		Target: target,
	}
}

// setInput computes the input values from the given request and builder config,
// setting them in the proto. Mutates the given *pb.Build. May panic if the
// builder config is invalid.
func setInput(ctx context.Context, req *pb.ScheduleBuildRequest, cfg *pb.BuilderConfig, build *pb.Build) error {
	build.Input = &pb.Build_Input{
		Properties: &structpb.Struct{},
	}

	if cfg.GetRecipe() != nil {
		// TODO(crbug/1042991): Deduplicate property parsing logic with config validation for properties.
		build.Input.Properties.Fields = make(map[string]*structpb.Value, len(cfg.Recipe.Properties)+len(cfg.Recipe.PropertiesJ)+1)
		for _, prop := range cfg.Recipe.Properties {
			k, v := strpair.Parse(prop)
			build.Input.Properties.Fields[k] = &structpb.Value{
				Kind: &structpb.Value_StringValue{
					StringValue: v,
				},
			}
		}

		// Values are JSON-encoded strings which need to be unmarshalled to structpb.Struct.
		// jsonpb unmarshals dicts to structpb.Struct, but cannot unmarshal directly to
		// structpb.Value, so create a dummy dict in order to get the structpb.Value.
		// TODO(crbug/1042991): Deduplicate legacy property parsing with buildbucket/cli.
		for _, prop := range cfg.Recipe.PropertiesJ {
			k, v := strpair.Parse(prop)
			s := &structpb.Struct{}
			v = fmt.Sprintf("{\"%s\": %s}", k, v)
			if err := protojson.Unmarshal([]byte(v), s); err != nil {
				// Builder config should have been validated already.
				panic(errors.Fmt("error parsing %q: %w", v, err))
			}
			build.Input.Properties.Fields[k] = s.Fields[k]
		}
		build.Input.Properties.Fields["recipe"] = &structpb.Value{
			Kind: &structpb.Value_StringValue{
				StringValue: cfg.Recipe.Name,
			},
		}
	} else if cfg.GetProperties() != "" {
		if err := protojson.Unmarshal([]byte(cfg.Properties), build.Input.Properties); err != nil {
			// Builder config should have been validated already.
			panic(errors.Fmt("error unmarshaling builder properties for %q: %w", cfg.GetName(), err))
		}
	}

	if build.Input.Properties.Fields == nil {
		build.Input.Properties.Fields = make(map[string]*structpb.Value, len(req.GetProperties().GetFields()))
	}

	allowedOverrides := stringset.NewFromSlice(cfg.GetAllowedPropertyOverrides()...)
	anyOverride := allowedOverrides.Has("*")
	for k, v := range req.GetProperties().GetFields() {
		if build.Input.Properties.Fields[k] != nil && !proto.Equal(build.Input.Properties.Fields[k], v) && !anyOverride && !allowedOverrides.Has(k) {
			return errors.Fmt("builder %q: property %q: %w", protoutil.FormatBuilderID(build.Builder), k, errInvalidPropertyOverride)
		}
		build.Input.Properties.Fields[k] = v
	}

	build.Input.GitilesCommit = req.GetGitilesCommit()
	build.Input.GerritChanges = req.GetGerritChanges()
	return nil
}

// setTags computes the tags from the given request, setting them in the proto.
// Mutates the given *pb.Build.
func setTags(req *pb.ScheduleBuildRequest, build *pb.Build, pRunID string) {
	tags := protoutil.StringPairMap(req.GetTags())
	if req.GetBuilder() != nil {
		tags.Add("builder", req.Builder.Builder)
	}
	if gc := req.GetGitilesCommit(); gc != nil {
		if buildset := protoutil.GitilesBuildSet(gc); buildset != "" {
			tags.Add("buildset", buildset)
		}
		tags.Add("gitiles_ref", gc.Ref)
	}
	for _, ch := range req.GetGerritChanges() {
		tags.Add("buildset", protoutil.GerritBuildSet(ch))
	}
	// Make `parent_task_id` a tag if buildbucket tracks the build's parent/child
	// relationship.
	if len(build.AncestorIds) > 0 {
		// TODO(crbug.com/1031205): Remove this to always use the parent build's
		// task_id to populate the tag.
		if req.GetSwarming().GetParentRunId() != "" {
			tags.Add("parent_task_id", req.Swarming.ParentRunId)
		} else if pRunID != "" {
			tags.Add("parent_task_id", pRunID)
		}
	}
	build.Tags = protoutil.StringPairs(tags)
}

// defGracePeriod is the default value for pb.Build.GracePeriod.
// See setTimeouts.
var defGracePeriod = durationpb.New(30 * time.Second)

// setTimeouts computes the timeouts from the given request and builder config,
// setting them in the proto. Mutates the given *pb.Build.
func setTimeouts(req *pb.ScheduleBuildRequest, cfg *pb.BuilderConfig, build *pb.Build) {
	// Timeouts in the request have highest precedence, followed by
	// values in the builder config, followed by default values.
	switch {
	case req.GetExecutionTimeout() != nil:
		build.ExecutionTimeout = req.ExecutionTimeout
	case cfg.GetExecutionTimeoutSecs() > 0:
		build.ExecutionTimeout = &durationpb.Duration{
			Seconds: int64(cfg.ExecutionTimeoutSecs),
		}
	default:
		build.ExecutionTimeout = durationpb.New(config.DefExecutionTimeout)
	}

	switch {
	case req.GetGracePeriod() != nil:
		build.GracePeriod = req.GracePeriod
	case cfg.GetGracePeriod() != nil:
		build.GracePeriod = cfg.GracePeriod
	default:
		build.GracePeriod = defGracePeriod
	}

	switch {
	case req.GetSchedulingTimeout() != nil:
		build.SchedulingTimeout = req.SchedulingTimeout
	case cfg.GetExpirationSecs() > 0:
		build.SchedulingTimeout = &durationpb.Duration{
			Seconds: int64(cfg.ExpirationSecs),
		}
	default:
		build.SchedulingTimeout = durationpb.New(config.DefSchedulingTimeout)
	}
}

// buildFromScheduleRequest returns a build proto created from the given
// request and builder config. Sets fields except those which can only be
// determined at creation time.
//
// TODO(b/371610971): Refactor the code to use a struct to organize the arguments.
func buildFromScheduleRequest(ctx context.Context, req *pb.ScheduleBuildRequest, ancestors []int64, pRunID string, cfg *pb.BuilderConfig, globalCfg *pb.SettingsCfg, params *scheduleBuildsParams) (b *pb.Build, err error) {
	b = &pb.Build{
		Builder:         req.Builder,
		Critical:        cfg.GetCritical(),
		WaitForCapacity: cfg.GetWaitForCapacity() == pb.Trinary_YES,
		Retriable:       cfg.GetRetriable(),
	}

	if cfg.GetDescriptionHtml() != "" {
		b.BuilderInfo = &pb.Build_BuilderInfo{
			Description: cfg.GetDescriptionHtml(),
		}
	}

	if req.Critical != pb.Trinary_UNSET {
		b.Critical = req.Critical
	}

	if req.Retriable != pb.Trinary_UNSET {
		b.Retriable = req.Retriable
	}

	if len(ancestors) > 0 {
		b.AncestorIds = ancestors
		// Temporarily accept req.CanOutliveParent to be unset, and treat it
		// the same as pb.Trinary_YES.
		// This is to prevent breakage due to unmatched timelines of deployments
		// (for example recipes rolls and bb CLI rolls).
		// TODO(crbug.com/1031205): after the parent tracking feature is stabled,
		// we should require req.CanOutliveParent to be set.
		b.CanOutliveParent = req.GetCanOutliveParent() != pb.Trinary_NO
	}

	setExecutable(req, cfg, b)
	setInfra(ctx, req, cfg, b, globalCfg) // Requires setExecutable.
	if err = setInput(ctx, req, cfg, b); err != nil {
		return
	}
	setTags(req, b, pRunID)
	setTimeouts(req, cfg, b)
	setExperiments(ctx, req, cfg, globalCfg, b, params)                 // Requires setExecutable, setInfra, setInput.
	if err = SetInfraBackend(ctx, req, cfg, b, globalCfg); err != nil { // Requires setExecutable, setInfra, setInput, setExperiments.
		return nil, err
	}
	if err := setInfraAgent(b, globalCfg); err != nil { // Requires setExecutable, setInfra, setExperiments, SetInfraBackend.
		// TODO(crbug.com/1266060) bubble up the error after TaskBackend workflow is ready.
		// The current ScheduleBuild doesn't need this info. Swallow it to not interrupt the normal workflow.
		logging.Warningf(ctx, "Failed to set build.Infra.Buildbucket.Agent for build %d: %s", b.Id, err)
	}
	// Sets the Backend.Config CIPD agent related fields only for swarming task backends
	if b.Infra.Backend != nil && strings.Contains(b.Infra.Backend.Task.Id.Target, "swarming") {
		setInfraBackendConfigAgent(b) // Requires setInfra, setInfraAgent
	}
	return
}

// setInfraAgent populate the agent info from the given settings.
// Mutates the given *pb.Build.
// The build.Builder, build.Canary, build.Exe build.Infra.Buildbucket
// and build.Infra.Backend must be set.
func setInfraAgent(build *pb.Build, globalCfg *pb.SettingsCfg) error {
	build.Infra.Buildbucket.Agent = &pb.BuildInfra_Buildbucket_Agent{}
	experiments := stringset.NewFromSlice(build.GetInput().GetExperiments()...)
	builderID := protoutil.FormatBuilderID(build.Builder)

	// TODO(crbug.com/1345722) In the future, bbagent will entirely manage the
	// user executable payload, which means Buildbucket should not specify the
	// payload path.
	// We should change the purpose field and use symbolic paths in the input
	// like "$exe" and "$agentUtils".
	// Reference: https://chromium-review.googlesource.com/c/infra/luci/luci-go/+/3792330/comments/734e18f7_b7f4726d
	build.Infra.Buildbucket.Agent.Purposes = map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
		"kitchen-checkout": pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
	}

	setInfraAgentInputData(build, globalCfg, experiments, builderID)
	if len(build.Infra.Buildbucket.Agent.Input.Data) > 0 {
		setCipdPackagesCache(build)
	}

	return setInfraAgentSource(build, globalCfg, experiments, builderID)
}

func addInfraAgentInputData(build *pb.Build, builderID, cipdServer, basePath string, experiments stringset.Set, packages []*pb.SwarmingSettings_Package) {
	inputData := build.Infra.Buildbucket.Agent.Input.Data
	purposes := build.Infra.Buildbucket.Agent.Purposes
	for _, p := range packages {
		if !builderMatches(builderID, p.Builders) {
			continue
		}

		if !experimentsMatch(experiments, p.GetIncludeOnExperiment(), p.GetOmitOnExperiment()) {
			continue
		}

		path := basePath
		if p.Subdir != "" {
			path = fmt.Sprintf("%s/%s", path, p.Subdir)
		}
		if _, ok := inputData[path]; !ok {
			inputData[path] = &pb.InputDataRef{
				DataType: &pb.InputDataRef_Cipd{
					Cipd: &pb.InputDataRef_CIPD{
						Server: cipdServer,
					},
				},
				OnPath: []string{path, fmt.Sprintf("%s/%s", path, "bin")},
			}
			if basePath == BbagentUtilPkgDir {
				purposes[path] = pb.BuildInfra_Buildbucket_Agent_PURPOSE_BBAGENT_UTILITY
			}
		}

		inputData[path].GetCipd().Specs = append(inputData[path].GetCipd().Specs, &pb.InputDataRef_CIPD_PkgSpec{
			Package: p.PackageName,
			Version: extractCipdVersion(p, build),
		})
	}
}

// setInfraAgentInputData populate input cipd info from the given settings.
// In the future, they can be also from per-builder-level or per-request-level.
// Mutates the given *pb.Build.
// The build.Builder, build.Canary, build.Exe, and build.Infra.Buildbucket.Agent must be set
func setInfraAgentInputData(build *pb.Build, globalCfg *pb.SettingsCfg, experiments stringset.Set, builderID string) {
	inputData := make(map[string]*pb.InputDataRef)
	build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
		Data: inputData,
	}

	// add cipd client.
	cipdServer := globalCfg.GetCipd().GetServer()
	version := globalCfg.GetCipd().GetSource().GetVersion()
	if build.Canary && globalCfg.GetCipd().GetSource().GetVersionCanary() != "" {
		version = globalCfg.GetCipd().GetSource().GetVersionCanary()
	}
	if version != "" {
		build.Infra.Buildbucket.Agent.Input.CipdSource = map[string]*pb.InputDataRef{
			CipdClientDir: {
				DataType: &pb.InputDataRef_Cipd{
					Cipd: &pb.InputDataRef_CIPD{
						Server: cipdServer,
						Specs: []*pb.InputDataRef_CIPD_PkgSpec{
							{
								Package: globalCfg.GetCipd().GetSource().GetPackageName(),
								Version: version,
							},
						},
					},
				},
				OnPath: []string{CipdClientDir, fmt.Sprintf("%s/%s", CipdClientDir, "bin")},
			},
		}
		build.Infra.Buildbucket.Agent.CipdClientCache = &pb.CacheEntry{
			// Sha the version to make sure the cache name matches
			// "^[a-z0-9_]{1,4096}$".
			Name: fmt.Sprintf("cipd_client_%x", sha256.Sum256([]byte(version))),
			Path: "cipd_client",
		}
	}

	// add user packages.
	addInfraAgentInputData(build, builderID, cipdServer, UserPackageDir, experiments, globalCfg.GetSwarming().GetUserPackages())

	// add bbagent utility packages.
	addInfraAgentInputData(build, builderID, cipdServer, BbagentUtilPkgDir, experiments, globalCfg.GetSwarming().GetBbagentUtilityPackages())

	if build.Exe.GetCipdPackage() != "" || build.Exe.GetCipdVersion() != "" {
		inputData["kitchen-checkout"] = &pb.InputDataRef{
			DataType: &pb.InputDataRef_Cipd{
				Cipd: &pb.InputDataRef_CIPD{
					Server: cipdServer,
					Specs: []*pb.InputDataRef_CIPD_PkgSpec{
						{
							Package: build.Exe.GetCipdPackage(),
							Version: build.Exe.GetCipdVersion(),
						},
					},
				},
			},
		}
	}
}

// setInfraAgentSource extracts bbagent source info from the given settings.
// In the future, they can be also from per-builder-level or per-request-level.
// Mutates the given *pb.Build.
// The build.Canary, build.Infra.Buildbucket.Agent must be set
func setInfraAgentSource(build *pb.Build, globalCfg *pb.SettingsCfg, experiments stringset.Set, builderID string) error {
	bbagent := globalCfg.GetSwarming().GetBbagentPackage()
	bbagentAlternatives := make([]*pb.SwarmingSettings_Package, 0, len(globalCfg.GetSwarming().GetAlternativeAgentPackages()))
	for _, p := range globalCfg.GetSwarming().GetAlternativeAgentPackages() {
		if !builderMatches(builderID, p.Builders) {
			continue
		}

		if !experimentsMatch(experiments, p.GetIncludeOnExperiment(), p.GetOmitOnExperiment()) {
			continue
		}

		bbagentAlternatives = append(bbagentAlternatives, p)
	}
	if len(bbagentAlternatives) > 1 {
		return errors.New("cannot decide buildbucket agent source")
	}
	if len(bbagentAlternatives) == 1 {
		bbagent = bbagentAlternatives[0]
	}
	if bbagent == nil {
		return nil
	}

	if !strings.HasSuffix(bbagent.PackageName, "/${platform}") {
		return errors.New("bad settings: bbagent package name must end with '/${platform}'")
	}
	cipdHost := globalCfg.GetCipd().GetServer()
	build.Infra.Buildbucket.Agent.Source = &pb.BuildInfra_Buildbucket_Agent_Source{
		DataType: &pb.BuildInfra_Buildbucket_Agent_Source_Cipd{
			Cipd: &pb.BuildInfra_Buildbucket_Agent_Source_CIPD{
				Package: bbagent.PackageName,
				Version: extractCipdVersion(bbagent, build),
				Server:  cipdHost,
			},
		},
	}
	return nil
}

// setInfraBackendConfigAgent extracts bbagent source info from the build proto.
// Mutates the given *pb.Build.
// The build.Infra.Buildbucket.Agent must be set
func setInfraBackendConfigAgent(b *pb.Build) {
	agentSource := b.Infra.Buildbucket.GetAgent().GetSource()
	b.Infra.Backend.Config.Fields["agent_binary_cipd_pkg"] = structpb.NewStringValue(agentSource.GetCipd().Package)
	b.Infra.Backend.Config.Fields["agent_binary_cipd_vers"] = structpb.NewStringValue(agentSource.GetCipd().Version)
	b.Infra.Backend.Config.Fields["agent_binary_cipd_server"] = structpb.NewStringValue(buildURL(agentSource.GetCipd().Server))
	// TODO(crbug.com/1420443): Remove this harcoding and use
	// globalCfg.GetSwarming().GetBbagentPackage().binary_agent_name.
	b.Infra.Backend.Config.Fields["agent_binary_cipd_filename"] = structpb.NewStringValue("bbagent${EXECUTABLE_SUFFIX}")
}

// setExperimentsFromProto sets experiments in the model (see model/build.go).
// build.Proto.Input.Experiments and
// build.Proto.Infra.Buildbucket.ExperimentReasons must be set (see setExperiments).
func setExperimentsFromProto(build *model.Build) {
	setExps := stringset.NewFromSlice(build.Proto.Input.Experiments...)
	for exp := range build.Proto.Infra.Buildbucket.ExperimentReasons {
		if !setExps.Has(exp) {
			build.Experiments = append(build.Experiments, fmt.Sprintf("-%s", exp))
		}
	}
	for _, exp := range build.Proto.Input.Experiments {
		build.Experiments = append(build.Experiments, fmt.Sprintf("+%s", exp))
	}
	sort.Strings(build.Experiments)

	build.Canary = build.Proto.Canary
	build.Experimental = build.Proto.Input.Experimental
}

func builderCustomMetrics(ctx context.Context, globalCfg *pb.SettingsCfg, cfg *pb.BuilderConfig) []model.CustomMetric {
	if len(cfg.GetCustomMetricDefinitions()) == 0 {
		return nil
	}

	gms := make(map[string]pb.CustomMetricBase, len(globalCfg.GetCustomMetrics()))
	for _, gm := range globalCfg.GetCustomMetrics() {
		gms[gm.Name] = gm.GetMetricBase()
	}

	cms := make([]model.CustomMetric, 0, len(cfg.CustomMetricDefinitions))
	for _, bcm := range cfg.CustomMetricDefinitions {
		base, ok := gms[bcm.Name]
		if !ok {
			// Was the metric removed from our global settings?
			logging.Warningf(ctx, "metric %s for builder %s not found in global settings", bcm.Name, cfg.Name)
			continue
		}
		cms = append(cms, model.CustomMetric{
			Base:   base,
			Metric: bcm,
		})
	}
	return cms
}

// normalizeSchedule converts deprecated fields to non-deprecated ones.
//
// In particular, this currently converts the Canary and Experimental fields to
// the non-deprecated Experiments field.
func normalizeSchedule(req *pb.ScheduleBuildRequest) {
	if req.Experiments == nil {
		req.Experiments = map[string]bool{}
	}

	if _, has := req.Experiments[bb.ExperimentBBCanarySoftware]; !has {
		if req.Canary == pb.Trinary_YES {
			req.Experiments[bb.ExperimentBBCanarySoftware] = true
		} else if req.Canary == pb.Trinary_NO {
			req.Experiments[bb.ExperimentBBCanarySoftware] = false
		}
		req.Canary = pb.Trinary_UNSET
	}

	if _, has := req.Experiments[bb.ExperimentNonProduction]; !has {
		if req.Experimental == pb.Trinary_YES {
			req.Experiments[bb.ExperimentNonProduction] = true
		} else if req.Experimental == pb.Trinary_NO {
			req.Experiments[bb.ExperimentNonProduction] = false
		}
		req.Experimental = pb.Trinary_UNSET
	}
}

// nonParamScheduleFields are ScheduleBuildRequest fields which do not count as
// custom build parameters, i.e. setting them only requires
// bbperms.BuildsAdd. Every other field is considered a custom parameter and
// requires bbperms.BuildsAddWithParams. New fields are thus treated as custom
// parameters by default.
//
// "tags" is handled separately, see protoutil.IsBenignTagKey.
var nonParamScheduleFields = stringset.NewFromSlice(
	"request_id",
	"template_build_id",
	"builder",
	"notify",
	"fields",
	"mask",
	"dry_run",
	// Parent tracking is guarded by separate permissions (addAsChild,
	// includeChild) or by the parent's build token.
	"parent_build_id",
	"can_outlive_parent",
	"swarming",
)

// hasCustomTags returns true if any of the tags has a key for which
// protoutil.IsBenignTagKey is false.
func hasCustomTags(tags []*pb.StringPair) bool {
	for _, t := range tags {
		if !protoutil.IsBenignTagKey(t.GetKey()) {
			return true
		}
	}
	return false
}

// hasCustomParams returns true if the request sets any custom build
// parameters, e.g. properties, gitiles_commit, gerrit_changes, dimensions,
// experiments, exe, timeouts, tags other than protoutil.IsBenignTagKey, etc.
func hasCustomParams(req *pb.ScheduleBuildRequest) bool {
	if hasCustomTags(req.GetTags()) {
		return true
	}
	found := false
	req.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if fd.Name() == "tags" {
			return true
		}
		if !nonParamScheduleFields.Has(string(fd.Name())) {
			found = true
			return false
		}
		return true
	})
	return found
}

// checkSchedulePermission checks the caller is allowed to schedule a build in
// the bucket.
//
// bbperms.BuildsAdd is always required. Scheduling a build with custom
// parameters additionally requires bbperms.BuildsAddWithParams.
func checkSchedulePermission(ctx context.Context, project, bucket string, withParams bool) error {
	if err := perm.HasInBucket(ctx, bbperms.BuildsAdd, project, bucket); err != nil {
		return err
	}
	if withParams {
		return perm.HasInBucket(ctx, bbperms.BuildsAddWithParams, project, bucket)
	}
	return nil
}

// validateScheduleBuild validates and authorizes the given request, returning
// a normalized version of the request and the field mask extracted from it.
//
// In particular replaces TemplateBuildId with the body of the corresponding
// build (prefetching its bucket if necessary).
func validateScheduleBuild(ctx context.Context, op *scheduleBuildOp, req *pb.ScheduleBuildRequest, allowInternalReqID bool) (*pb.ScheduleBuildRequest, *model.BuildMask, error) {
	// Must be computed on the request as sent by the caller, i.e. before
	// normalization and before applying template_build_id. Parameters copied
	// from a template build are not considered custom.
	withParams := hasCustomParams(req)

	pBld, err := op.Parents.parentBuildForRequest(req)
	if err != nil && req.DryRun {
		// If the request is to actually create a build, we need to dedup before
		// returning the parent error.
		// For example, if a request has created a child build, then retrying that
		// request later should return that child build, even if the parent has
		// ended at time of retrying.
		// Later in prepareBuild after best-effort batch level builds deduplication
		// the parent error will be rechecked. And we will return the `parent has
		// ended` error at that time.
		// For dry run we should just return the error right away since it has
		// nothing to do with build deduplication.
		return nil, nil, err
	}
	if err = validateSchedule(ctx, req, op.WellKnownExperiments, pBld); err != nil {
		return nil, nil, appstatus.BadRequest(err)
	}
	if err := validateRequestID(req.GetRequestId(), allowInternalReqID); err != nil {
		return nil, nil, appstatus.BadRequest(err)
	}
	normalizeSchedule(req)

	m, err := model.NewBuildMask("", req.Fields, req.Mask)
	if err != nil {
		return nil, nil, appstatus.BadRequest(errors.Fmt("invalid mask: %w", err))
	}

	if req, err = scheduleRequestFromTemplate(ctx, req); err != nil {
		return nil, nil, err
	}

	// This is needed in case `template_build_id` was used. The bucket the builder
	// is in might not have been fetched yet.
	bucketID := protoutil.FormatBucketID(req.Builder.Project, req.Builder.Bucket)
	if err := op.Buckets.Prefetch(ctx, bucketID); err != nil {
		return nil, nil, appstatus.Errorf(codes.Internal, "failed to fetch bucket config: %s", err)
	}

	bkt := req.Builder.Bucket
	if req.GetShadowInput() != nil {
		shadow := op.Buckets.ShadowBucket(bucketID)
		if shadow == "" || shadow == req.Builder.Bucket {
			return nil, nil, appstatus.BadRequest(errors.New("scheduling a shadow build in the original bucket is not allowed"))
		}
		bkt = shadow
	}

	if err = checkSchedulePermission(ctx, req.Builder.Project, bkt, withParams); err != nil {
		return nil, nil, err
	}
	if req.ParentBuildId != 0 {
		if err = perm.HasInBucket(ctx, bbperms.BuildsAddAsChild, req.Builder.Project, bkt); err != nil {
			return nil, nil, err
		}
		if err = perm.HasInBuilder(ctx, bbperms.BuildsIncludeChild, pBld.Proto.Builder); err != nil {
			return nil, nil, err
		}
	}
	return req, m, nil
}

// ScheduleBuild handles a request to schedule a build.
//
// Implements pb.BuildsServer.
func (b *Builds) ScheduleBuild(ctx context.Context, req *pb.ScheduleBuildRequest) (*pb.Build, error) {
	builds, merr := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, &scheduleBuildsParams{})
	return builds[0], merr[0]
}

// totalBatchFailure constructs a MultiError that has `err` in all positions.
func totalBatchFailure(err error, count int) ([]*pb.Build, errors.MultiError) {
	return slices.Repeat([]*pb.Build{nil}, count),
		errors.NewMultiError(slices.Repeat([]error{err}, count)...)
}

// scheduleBuildsParams holds parameters for scheduleBuilds call.
type scheduleBuildsParams struct {
	// LaunchAsNative, if true, indicates to launch all builds as native builds,
	// regardless of how their ExperimentRunInTurboCI experiment evaluates.
	//
	// This is used by RunStage implementation.
	LaunchAsNative bool

	// OverrideParent, if set, will be used as a parent build of all launched
	// builds, regardless of parent_build_id or the build token (or lack thereof).
	//
	// This is used by ValidateStage and RunStage implementation.
	OverrideParent *model.Build

	// Additional TurboCI Stage attempt info to save with the build.
	//
	// They are used by RunStage implementation. There must be only one
	// build to schedule in this case.
	StageAttemptID    string
	StageAttemptToken string

	// TurboCIHost is TurboCI orchestrator's hostname.
	TurboCIHost string

	// AllowInternalRequestID is true to indicate request_id might be generated.
	AllowInternalRequestID bool
}

// scheduleBuilds handles requests to schedule a batch of builds.
//
// It does full request processing, including validation, authorization and
// trimming of the result based on the build mask in requests.
//
// The length of returned builds and errors always equal to the len(reqs).
func scheduleBuilds(ctx context.Context, reqs []*pb.ScheduleBuildRequest, params *scheduleBuildsParams) ([]*pb.Build, errors.MultiError) {
	if len(reqs) == 0 {
		return nil, nil
	}
	if params == nil {
		params = &scheduleBuildsParams{}
	}

	if len(reqs) > 1 && params.StageAttemptID != "" {
		panic("stage attempt must map to a single build")
	}

	// When LaunchAsNative is true, we aren't going to touch Turbo CI, don't need
	// its OAuth scope (and likely don't have it).
	if !params.LaunchAsNative {
		checkTurboCIOAuthScope(ctx)
	}

	// Prepare by fetching configs and parent builds.
	op, err := newScheduleBuildOp(ctx, reqs, params.OverrideParent)
	if err != nil {
		return totalBatchFailure(err, len(reqs))
	}

	// Validate requests (including ACLs), expand TemplateBuildId. This can fetch
	// builds, so do it in parallel.
	eg, _ := errgroup.WithContext(ctx)
	eg.SetLimit(64)
	for i, req := range op.Reqs {
		eg.Go(func() error {
			updatedReq, mask, err := validateScheduleBuild(ctx, op, req, params.AllowInternalRequestID)
			if err != nil {
				op.Errs[i] = err
			} else {
				op.Reqs[i], op.Masks[i] = updatedReq, mask
			}
			return nil
		})
	}
	eg.Wait()
	op.UpdateReqMap()

	// Pre-batch best-effort deduplication.
	builds := findDuppedBldsForAllReqs(ctx, reqs)
	if builds != nil {
		for i, req := range op.Reqs {
			op.SetBuild(req, builds[i])
		}
		return op.Finalize(ctx)
	}

	// Now that we have expanded TemplateBuildId and know all involved builders,
	// we can fetch their configs. This updates op.Errs in place on errors.
	op.PrefetchBuilders(ctx)

	// Prepare *model.Build entities, but do not store them yet.
	for _, req := range op.Pending() {
		build, err := prepareNewBuild(ctx, op, params, req)
		if err != nil {
			op.Fail(req, err)
		} else {
			op.SetBuild(req, build)
		}
	}

	// If this was a dry run, we are done.
	if op.DryRun {
		return op.Finalize(ctx)
	}

	// Categorize builds by the strategy we want to launch them with.
	var batches []*batchToLaunch
	if params.LaunchAsNative {
		// If asked to launch builds natively via Buildbucket, do it. Happens from
		// inside RunStage implementation: these builds are Turbo CI builds (this is
		// how they ended up in RunStage), but at this point we actually need to
		// submit them as Buildbucket native builds.
		batches = []*batchToLaunch{nativeBatchToLaunch(op)}
	} else {
		batches = splitByLaunchStrategy(op)
	}

	// Execute all launches in parallel. This updates *model.Build entities
	// in place on success or fills in op.Fail error on errors.
	bldrsMCB := buildersWithMCB(op.Builders)
	eg, _ = errgroup.WithContext(ctx)
	eg.SetLimit(64)
	for _, batch := range batches {
		eg.Go(func() error {
			merr := batch.launch(ctx, bldrsMCB)
			if merr.First() == nil {
				return nil
			}
			for idx, req := range batch.reqs {
				if merr[idx] != nil {
					op.Fail(req, merr[idx])
				}
			}
			return nil
		})
	}
	eg.Wait()

	return op.Finalize(ctx)
}

// prepareNewBuild initializes *model.Build, but doesn't store it yet.
//
// Recognizes dynamic builders and applies shadow bucket adjustments if
// necessary.
func prepareNewBuild(ctx context.Context, op *scheduleBuildOp, params *scheduleBuildsParams, req *pb.ScheduleBuildRequest) (*model.Build, error) {
	pBld, err := op.Parents.parentBuildForRequest(req)
	if err != nil {
		return nil, errors.Fmt("error getting the parent build: %w", err)
	}

	// Any error here would have been caught by op.Parents.parentBuildForRequest.
	ancestors, _ := op.Parents.ancestorsForRequest(req)
	pRunID, _ := op.Parents.parentRunIDForRequest(req)
	pInfra, _ := op.Parents.parentInfraForRequest(req)

	// Get the bucket config to check if it is a dynamic bucket.
	bucket := protoutil.FormatBucketID(req.Builder.Project, req.Builder.Bucket)
	bucketCfg := op.Buckets.Bucket(bucket)
	dynamicBucket := bucketCfg.GetSwarming() == nil && bucketCfg.GetDynamicBuilderTemplate() != nil

	// Get the builder config (perhaps a dynamic one).
	var cfg *pb.BuilderConfig
	if dynamicBucket {
		cfg = bucketCfg.GetDynamicBuilderTemplate().GetTemplate()
	} else {
		cfg = op.Builders[protoutil.FormatBuilderID(req.Builder)]
	}
	if cfg == nil {
		return nil, appstatus.Errorf(codes.Internal, "builder %q is unexpectedly missing its config", protoutil.FormatBuilderID(req.Builder))
	}

	// Prepare the build proto.
	var buildPb *pb.Build
	if req.ShadowInput != nil {
		// Prepare a build with shadow info.
		buildPb, err = synthesizeShadowBuild(ctx, req, ancestors, op.Buckets.ShadowBucket(bucket), op.GlobalCfg, cfg)
		if err != nil {
			return nil, appstatus.Errorf(codes.InvalidArgument, "synthesizing shadow build: %s", err)
		}
		if pBld != nil && req.ShadowInput.InheritFromParent {
			// Inherit agent input and agent source from the parent build.
			buildPb.Infra.Buildbucket.Agent.Input = pInfra.Proto.Buildbucket.Agent.Input
			buildPb.Infra.Buildbucket.Agent.Source = pInfra.Proto.Buildbucket.Agent.Source
			buildPb.Exe = pBld.Proto.Exe
			if len(buildPb.Infra.Buildbucket.Agent.Input.Data) > 0 {
				setCipdPackagesCache(buildPb)
			}
		}
	} else {
		buildPb, err = buildFromScheduleRequest(ctx, req, ancestors, pRunID, cfg, op.GlobalCfg, params)
		if err != nil {
			return nil, appstatus.Errorf(codes.InvalidArgument, "generating build from request: %s", err)
		}
	}

	if params.TurboCIHost != "" {
		buildPb.Infra.Turboci = &pb.BuildInfra_TurboCI{
			Hostname:       params.TurboCIHost,
			StageAttemptId: params.StageAttemptID,
		}
	}

	// Wrap the proto into an entity.
	build := &model.Build{
		Proto:  buildPb,
		IsLuci: true,
		Tags:   stringset.NewFromSlice(protoutil.StringPairMap(buildPb.Tags).Format()...).ToSortedSlice(),
		PubSubCallback: model.PubSubCallback{
			Topic:    req.GetNotify().GetPubsubTopic(),
			UserData: req.GetNotify().GetUserData(),
		},
		CustomMetrics: builderCustomMetrics(ctx, op.GlobalCfg, cfg),
	}
	setExperimentsFromProto(build)

	// Verify we do not exceed Swarming task slices limit.
	exp := make(map[int64]struct{})
	for _, d := range build.Proto.Infra.GetSwarming().GetTaskDimensions() {
		exp[d.Expiration.GetSeconds()] = struct{}{}
	}
	if len(exp) > 6 {
		return nil, appstatus.BadRequest(errors.Fmt("build contains more than 6 unique expirations"))
	}

	// Set TurboCI stage attempt info.
	build.StageAttemptID = params.StageAttemptID
	build.StageAttemptToken = params.StageAttemptToken
	return build, nil
}

// mergeErrs merges errs into origErrs according to the idxMapper.
func mergeErrs(origErrs, errs errors.MultiError, reason string, idxMapper func(int) int) errors.MultiError {
	for i, err := range errs {
		if err != nil {
			if reason != "" {
				origErrs[idxMapper(i)] = errors.Fmt("%s: %w", reason, err)
			} else {
				origErrs[idxMapper(i)] = err
			}
		}
	}
	return origErrs
}

func extractCipdVersion(p *pb.SwarmingSettings_Package, b *pb.Build) string {
	if b.Canary && p.VersionCanary != "" {
		return p.VersionCanary
	}
	return p.Version
}

// setCipdPackagesCache sets the named cache for bbagent downloaded cipd packages.
// build.Infra.Backend must be set.
func setCipdPackagesCache(build *pb.Build) {
	sa := taskServiceAccount(build.Infra)
	build.Infra.Buildbucket.Agent.CipdPackagesCache = &pb.CacheEntry{
		Name: fmt.Sprintf("cipd_cache_%x", sha256.Sum256([]byte(sa))),
		Path: "cipd_cache",
	}
}

func buildURL(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		panic(fmt.Sprintf("invalid base URL: %s", err))
	}
	if u.Scheme == "" {
		u.Scheme = "https"
	}
	return u.String()
}

// findDuppedBldsForAllReqs finds the duplicated builds for all of the reqs.
//
// It is best effort with some simplifications:
//   - It only works if all requests have the duplicated builds, and only then
//     it returns a slice of *model.Build with len(reqs). If some but not all
//     requests have duplicates, they will be handled later in CreateBuilds.
//   - If encounters any failure, it doesn't fail to let the schedule builds
//     operation continue.
func findDuppedBldsForAllReqs(ctx context.Context, reqs []*pb.ScheduleBuildRequest) []*model.Build {
	toGet := make([]*model.RequestID, len(reqs))
	for i, req := range reqs {
		if req.GetRequestId() == "" {
			// Cannot dedup without request ID, bail out.
			return nil
		}
		toGet[i] = model.NewRequestID(ctx, 0, clock.Now(ctx), req.GetRequestId())
	}

	if err := datastore.Get(ctx, toGet); err != nil {
		// Either a real error or some RequestID entities don't exist, either way, bail out.
		return nil
	}

	builds := make([]*model.Build, len(reqs))
	for i, ent := range toGet {
		builds[i] = &model.Build{ID: ent.BuildID}
	}
	if err := datastore.Get(ctx, builds); err != nil {
		// Either a real error or some Build entities don't exist, either way, bail out.
		return nil
	}
	return builds
}
