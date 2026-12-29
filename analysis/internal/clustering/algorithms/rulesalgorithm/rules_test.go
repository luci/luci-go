// Copyright 2022 The LUCI Authors.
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

package rulesalgorithm

import (
	"sort"
	"testing"
	"time"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/analysis/internal/clustering"
	"go.chromium.org/luci/analysis/internal/clustering/rules"
	"go.chromium.org/luci/analysis/internal/clustering/rules/cache"
	pb "go.chromium.org/luci/analysis/proto/v1"
)

func TestAlgorithm(t *testing.T) {
	t.Run(`Name`, func(t *testing.T) {
		// Algorithm name should be valid.
		assert.Loosely(t, clustering.AlgorithmRe.MatchString(AlgorithmName), should.BeTrue)
	})
	t.Run(`Cluster from scratch`, func(t *testing.T) {
		a := &Algorithm{}
		existingRulesVersion := rules.StartingEpoch
		t.Run(`Empty Rules`, func(t *testing.T) {
			ids := make(map[string]struct{})
			ruleset := &cache.Ruleset{}
			a.Cluster(ruleset, existingRulesVersion, ids, &clustering.Failure{
				Reason: &pb.FailureReason{PrimaryErrorMessage: "Null pointer exception at ip 0x45637271"},
			})
			assert.Loosely(t, ids, should.BeEmpty)
		})
		t.Run(`With Rules`, func(t *testing.T) {
			ruleOnTest, err := cache.NewCachedRule(
				rules.NewRule(100).
					WithRuleDefinition(`test = "://module!junit:package:class#method_one"`).
					Build())
			assert.Loosely(t, err, should.BeNil)
			ruleOnReason, err := cache.NewCachedRule(
				rules.NewRule(101).
					WithRuleDefinition(`reason LIKE "failed to connect to %.%.%.%"`).
					Build())
			assert.Loosely(t, err, should.BeNil)
			ruleOnKind, err := cache.NewCachedRule(
				rules.NewRule(102).
					WithRuleDefinition(`failure_reason.kind = "CRASH"`).
					Build())
			assert.Loosely(t, err, should.BeNil)
			ruleOnTimeout, err := cache.NewCachedRule(
				rules.NewRule(103).
					WithRuleDefinition(`failure_reason.kind = "TIMEOUT"`).
					Build())
			assert.Loosely(t, err, should.BeNil)
			ruleOnSecondaryError, err := cache.NewCachedRule(
				rules.NewRule(104).
					WithRuleDefinition(`ANY_LIKE(failure_reason.errors.message, "%kernel panic%")`).
					Build())
			assert.Loosely(t, err, should.BeNil)
			ruleOnTrace, err := cache.NewCachedRule(
				rules.NewRule(105).
					WithRuleDefinition(`ANY_LIKE(failure_reason.errors.trace, "%panic.c:%")`).
					Build())
			assert.Loosely(t, err, should.BeNil)
			ruleOnAnyEquals, err := cache.NewCachedRule(
				rules.NewRule(106).
					WithRuleDefinition(`ANY_EQUALS(failure_reason.errors.message, "out of memory")`).
					Build())
			assert.Loosely(t, err, should.BeNil)
			ruleOnAnyRegexp, err := cache.NewCachedRule(
				rules.NewRule(107).
					WithRuleDefinition(`ANY_REGEXP_CONTAINS(failure_reason.errors.message, "fatal (signal|exception)")`).
					Build())
			assert.Loosely(t, err, should.BeNil)

			rulesVersion := rules.Version{
				Predicates: time.Now(),
			}
			lastUpdated := time.Now()
			rules := []*cache.CachedRule{
				ruleOnTest, ruleOnReason, ruleOnKind, ruleOnTimeout,
				ruleOnSecondaryError, ruleOnTrace, ruleOnAnyEquals, ruleOnAnyRegexp,
			}
			ruleset := cache.NewRuleset("myproject", rules, rulesVersion, lastUpdated)

			t.Run(`Without failure reason`, func(t *testing.T) {
				t.Run(`Matching`, func(t *testing.T) {
					ids := make(map[string]struct{})
					a.Cluster(ruleset, existingRulesVersion, ids, &clustering.Failure{
						TestID: "://module!junit:package:class#method_one",
					})
					assert.Loosely(t, ids, should.Match(map[string]struct{}{
						ruleOnTest.Rule.RuleID: {},
					}))
				})
				t.Run(`Non-matcing`, func(t *testing.T) {
					ids := make(map[string]struct{})
					a.Cluster(ruleset, existingRulesVersion, ids, &clustering.Failure{
						TestID: "://module!junit:package:class#method_two",
					})
					assert.Loosely(t, ids, should.BeEmpty)
				})
			})
			t.Run(`Matches one`, func(t *testing.T) {
				ids := make(map[string]struct{})
				a.Cluster(ruleset, existingRulesVersion, ids, &clustering.Failure{
					TestID: "://module!junit:package:class#method_three",
					Reason: &pb.FailureReason{
						PrimaryErrorMessage: "failed to connect to 192.168.0.1",
					},
				})
				assert.Loosely(t, ids, should.Match(map[string]struct{}{
					ruleOnReason.Rule.RuleID: {},
				}))
			})
			t.Run(`Matches multiple`, func(t *testing.T) {
				ids := make(map[string]struct{})
				a.Cluster(ruleset, existingRulesVersion, ids, &clustering.Failure{
					TestID: "://module!junit:package:class#method_one",
					Reason: &pb.FailureReason{
						PrimaryErrorMessage: "failed to connect to 192.168.0.1",
					},
				})
				expectedIDs := []string{ruleOnTest.Rule.RuleID, ruleOnReason.Rule.RuleID}
				sort.Strings(expectedIDs)
				assert.Loosely(t, ids, should.Match(map[string]struct{}{
					ruleOnTest.Rule.RuleID:   {},
					ruleOnReason.Rule.RuleID: {},
				}))
			})
			t.Run(`Matches on PreviousTestID, if set`, func(t *testing.T) {
				ids := make(map[string]struct{})
				a.Cluster(ruleset, existingRulesVersion, ids, &clustering.Failure{
					TestID:         "://module!junit:package:class#new_method",
					PreviousTestID: "://module!junit:package:class#method_one",
				})
				expectedIDs := []string{ruleOnTest.Rule.RuleID, ruleOnReason.Rule.RuleID}
				sort.Strings(expectedIDs)
				assert.Loosely(t, ids, should.Match(map[string]struct{}{
					ruleOnTest.Rule.RuleID: {},
				}))
			})
			t.Run(`Multi-error failure reason`, func(t *testing.T) {
				ids := make(map[string]struct{})
				failure := &clustering.Failure{
					TestID: "://module!junit:package:class#other_method",
					Reason: &pb.FailureReason{
						Kind:                pb.FailureReason_CRASH,
						PrimaryErrorMessage: "process crashed",
						Errors: []*pb.FailureReason_Error{
							{
								Message: "process crashed",
								Trace:   "main.go:10",
							},
							{
								Message: "kernel panic: fatal exception",
								Trace:   "kernel/panic.c:123",
							},
							{
								Message: "out of memory",
								Trace:   "alloc.go:45",
							},
						},
					},
				}
				a.Cluster(ruleset, existingRulesVersion, ids, failure)
				assert.Loosely(t, ids, should.Match(map[string]struct{}{
					ruleOnKind.Rule.RuleID:           {},
					ruleOnSecondaryError.Rule.RuleID: {},
					ruleOnTrace.Rule.RuleID:          {},
					ruleOnAnyEquals.Rule.RuleID:      {},
					ruleOnAnyRegexp.Rule.RuleID:      {},
				}))
			})
			t.Run(`Multi-error failure reason with PreviousTestID`, func(t *testing.T) {
				ids := make(map[string]struct{})
				failure := &clustering.Failure{
					TestID:         "://module!junit:package:class#new_method",
					PreviousTestID: "://module!junit:package:class#method_one",
					Reason: &pb.FailureReason{
						Kind: pb.FailureReason_CRASH,
						Errors: []*pb.FailureReason_Error{
							{
								Message: "out of memory",
							},
						},
					},
				}
				a.Cluster(ruleset, existingRulesVersion, ids, failure)
				assert.Loosely(t, ids, should.Match(map[string]struct{}{
					ruleOnTest.Rule.RuleID:      {},
					ruleOnKind.Rule.RuleID:      {},
					ruleOnAnyEquals.Rule.RuleID: {},
				}))
			})
		})
	})
	t.Run(`Cluster incrementally`, func(t *testing.T) {
		a := &Algorithm{}
		originalRulesVersion := time.Date(2020, time.January, 1, 1, 0, 0, 0, time.UTC)
		testFailure := &clustering.Failure{
			TestID: "://module!junit:package:class#method_one",
			Reason: &pb.FailureReason{
				PrimaryErrorMessage: "failed to connect to 192.168.0.1",
			},
		}

		// The ruleset we are incrementally clustering with has a new rule
		// (rule 3) and no longer has rule 2. We silently set the definition
		// of rule1 to FALSE without changing its last updated time (this
		// should never happen in reality) to check it is never evaluated.
		rule1, err := cache.NewCachedRule(
			rules.NewRule(100).WithRuleDefinition(`FALSE`).
				WithPredicateLastUpdateTime(originalRulesVersion).Build())
		assert.Loosely(t, err, should.BeNil)
		rule3, err := cache.NewCachedRule(
			rules.NewRule(102).
				WithRuleDefinition(`reason LIKE "failed to connect to %"`).
				WithPredicateLastUpdateTime(originalRulesVersion.Add(time.Hour)).Build())
		assert.Loosely(t, err, should.BeNil)

		rs := []*cache.CachedRule{rule1, rule3}
		newRulesVersion := rules.Version{
			Predicates: originalRulesVersion.Add(time.Hour),
		}
		lastUpdated := time.Now()
		secondRuleset := cache.NewRuleset("myproject", rs, newRulesVersion, lastUpdated)

		ids := map[string]struct{}{
			rule1.Rule.RuleID: {},
			"rule2-id":        {},
		}

		// Test incrementally clustering leads to the correct outcome,
		// matching rule 3 and unmatching rule 2.
		a.Cluster(secondRuleset, originalRulesVersion, ids, testFailure)
		assert.Loosely(t, ids, should.Match(map[string]struct{}{
			rule1.Rule.RuleID: {},
			rule3.Rule.RuleID: {},
		}))
	})
}
