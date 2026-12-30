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

package cache

import (
	"context"
	"sort"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/caching"

	"go.chromium.org/luci/analysis/internal/bugs"
	"go.chromium.org/luci/analysis/internal/clustering/rules"
	"go.chromium.org/luci/analysis/internal/testutil"
)

var cache = caching.RegisterLRUCache[string, *Ruleset](50)

func TestRulesCache(t *testing.T) {
	type cacheEnv struct {
		ctx  context.Context
		tc   testclock.TestClock
		test func(t *testing.T, minimumPredicatesVerison time.Time, expectedRules []*rules.Entry, expectedVersion rules.Version)
	}
	setup := func(t *testing.T) *cacheEnv {
		t.Helper()
		ctx := testutil.IntegrationTestContext(t)
		ctx, tc := testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
		ctx = caching.WithEmptyProcessCache(ctx)

		rc := NewRulesCache(cache)
		err := rules.SetForTesting(ctx, t, nil)
		assert.Loosely(t, err, should.BeNil)

		test := func(t *testing.T, minimumPredicatesVerison time.Time, expectedRules []*rules.Entry, expectedVersion rules.Version) {
			t.Helper()
			// Tests the content of the cache is as expected.
			ruleset, err := rc.Ruleset(ctx, "myproject", minimumPredicatesVerison)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, ruleset.Version, should.Match(expectedVersion))

			activeRules := 0
			for _, e := range expectedRules {
				if e.IsActive {
					activeRules++
				}
			}
			assert.Loosely(t, len(ruleset.ActiveRulesSorted), should.Equal(activeRules))
			assert.Loosely(t, len(ruleset.ActiveRulesByID), should.Equal(activeRules))

			sortedExpectedRules := sortRulesByPredicateLastUpdated(expectedRules)

			actualRuleIndex := 0
			for _, e := range sortedExpectedRules {
				if e.IsActive {
					a := ruleset.ActiveRulesSorted[actualRuleIndex]
					assert.Loosely(t, a.Rule, should.Match(*e))
					// Technically (*lang.Expr).String() may not get us
					// back the original rule if RuleDefinition didn't use
					// normalised formatting. But for this test, we use
					// normalised formatting, so that is not an issue.
					assert.Loosely(t, a.Expr, should.NotBeNil)
					assert.Loosely(t, a.Expr.String(), should.Equal(e.RuleDefinition))
					actualRuleIndex++

					a2, ok := ruleset.ActiveRulesByID[a.Rule.RuleID]
					assert.Loosely(t, ok, should.BeTrue)
					assert.Loosely(t, a2.Rule, should.Match(*e))
				}
			}
			assert.Loosely(t, len(ruleset.ActiveRulesWithPredicateUpdatedSince(rules.StartingEpoch)), should.Equal(activeRules))
			assert.Loosely(t, len(ruleset.ActiveRulesWithPredicateUpdatedSince(time.Date(2100, time.January, 1, 1, 0, 0, 0, time.UTC))), should.BeZero)
		}

		return &cacheEnv{
			ctx:  ctx,
			tc:   tc,
			test: test,
		}
	}

	t.Run(`Initially Empty`, func(t *testing.T) {
		setupInitiallyEmpty := func(t *testing.T) *cacheEnv {
			t.Helper()
			e := setup(t)
			err := rules.SetForTesting(e.ctx, t, nil)
			assert.Loosely(t, err, should.BeNil)
			e.test(t, rules.StartingEpoch, nil, rules.StartingVersion)
			return e
		}

		t.Run(`Then Empty`, func(t *testing.T) {
			e := setupInitiallyEmpty(t)
			// Test cache.
			e.test(t, rules.StartingEpoch, nil, rules.StartingVersion)

			e.tc.Add(refreshInterval)

			e.test(t, rules.StartingEpoch, nil, rules.StartingVersion)
			e.test(t, rules.StartingEpoch, nil, rules.StartingVersion)
		})
		t.Run(`Then Non-Empty`, func(t *testing.T) {
			setupThenNonEmpty := func(t *testing.T) (*cacheEnv, []*rules.Entry, rules.Version) {
				t.Helper()
				e := setupInitiallyEmpty(t)
				// Spanner commit timestamps are in microsecond
				// (not nanosecond) granularity, and some Spanner timestamp
				// operators truncates to microseconds. For this
				// reason, we use microsecond resolution timestamps
				// when testing.
				reference := time.Date(2020, 1, 2, 3, 4, 5, 6000, time.UTC)

				rs := []*rules.Entry{
					rules.NewRule(100).
						WithLastUpdateTime(reference.Add(-1 * time.Hour)).
						WithPredicateLastUpdateTime(reference.Add(-2 * time.Hour)).
						Build(),
					rules.NewRule(101).WithActive(false).
						WithLastUpdateTime(reference.Add(1 * time.Hour)).
						WithPredicateLastUpdateTime(reference).
						Build(),
				}
				err := rules.SetForTesting(e.ctx, t, rs)
				assert.Loosely(t, err, should.BeNil)

				expectedRulesVersion := rules.Version{
					Total:      reference.Add(1 * time.Hour),
					Predicates: reference,
				}
				return e, rs, expectedRulesVersion
			}

			t.Run(`By Strong Read`, func(t *testing.T) {
				e, rs, expectedRulesVersion := setupThenNonEmpty(t)
				e.test(t, StrongRead, rs, expectedRulesVersion)
				e.test(t, StrongRead, rs, expectedRulesVersion)
			})
			t.Run(`By Requesting Version`, func(t *testing.T) {
				e, rs, expectedRulesVersion := setupThenNonEmpty(t)
				e.test(t, expectedRulesVersion.Predicates, rs, expectedRulesVersion)
			})
			t.Run(`By Cache Expiry`, func(t *testing.T) {
				e, rs, expectedRulesVersion := setupThenNonEmpty(t)
				// Test cache is working and still returning the old value.
				e.tc.Add(refreshInterval / 2)
				e.test(t, rules.StartingEpoch, nil, rules.StartingVersion)

				e.tc.Add(refreshInterval)

				e.test(t, rules.StartingEpoch, rs, expectedRulesVersion)
				e.test(t, rules.StartingEpoch, rs, expectedRulesVersion)
			})
		})
	})
	t.Run(`Initially Non-Empty`, func(t *testing.T) {
		type nonEmptyEnv struct {
			*cacheEnv
			reference            time.Time
			ruleOne              *rules.RuleBuilder
			ruleTwo              *rules.RuleBuilder
			ruleThree            *rules.RuleBuilder
			rs                   []*rules.Entry
			expectedRulesVersion rules.Version
		}
		setupInitiallyNonEmpty := func(t *testing.T) *nonEmptyEnv {
			t.Helper()
			e := setup(t)
			reference := time.Date(2021, 1, 2, 3, 4, 5, 6000, time.UTC)

			ruleOne := rules.NewRule(100).
				WithLastUpdateTime(reference.Add(-2 * time.Hour)).
				WithPredicateLastUpdateTime(reference.Add(-3 * time.Hour))
			ruleTwo := rules.NewRule(101).
				WithLastUpdateTime(reference.Add(-2 * time.Hour)).
				WithPredicateLastUpdateTime(reference.Add(-3 * time.Hour))
			ruleThree := rules.NewRule(102).WithActive(false).
				WithLastUpdateTime(reference).
				WithPredicateLastUpdateTime(reference.Add(-1 * time.Hour))

			rs := []*rules.Entry{
				ruleOne.Build(),
				ruleTwo.Build(),
				ruleThree.Build(),
			}
			err := rules.SetForTesting(e.ctx, t, rs)
			assert.Loosely(t, err, should.BeNil)

			expectedRulesVersion := rules.Version{
				Total:      reference,
				Predicates: reference.Add(-1 * time.Hour),
			}
			e.test(t, rules.StartingEpoch, rs, expectedRulesVersion)
			return &nonEmptyEnv{
				cacheEnv:             e,
				reference:            reference,
				ruleOne:              ruleOne,
				ruleTwo:              ruleTwo,
				ruleThree:            ruleThree,
				rs:                   rs,
				expectedRulesVersion: expectedRulesVersion,
			}
		}

		t.Run(`Then Empty`, func(t *testing.T) {
			setupThenEmpty := func(t *testing.T) (*nonEmptyEnv, []*rules.Entry, rules.Version, rules.Version) {
				t.Helper()
				e := setupInitiallyNonEmpty(t)
				// Mark all rules inactive.
				newRules := []*rules.Entry{
					e.ruleOne.WithActive(false).
						WithLastUpdateTime(e.reference.Add(4 * time.Hour)).
						WithPredicateLastUpdateTime(e.reference.Add(3 * time.Hour)).
						Build(),
					e.ruleTwo.WithActive(false).
						WithLastUpdateTime(e.reference.Add(2 * time.Hour)).
						WithPredicateLastUpdateTime(e.reference.Add(1 * time.Hour)).
						Build(),
					e.ruleThree.WithActive(false).
						WithLastUpdateTime(e.reference.Add(2 * time.Hour)).
						WithPredicateLastUpdateTime(e.reference.Add(1 * time.Hour)).
						Build(),
				}
				err := rules.SetForTesting(e.ctx, t, newRules)
				assert.Loosely(t, err, should.BeNil)

				oldRulesVersion := e.expectedRulesVersion
				expectedRulesVersion := rules.Version{
					Total:      e.reference.Add(4 * time.Hour),
					Predicates: e.reference.Add(3 * time.Hour),
				}
				return e, newRules, oldRulesVersion, expectedRulesVersion
			}

			t.Run(`By Strong Read`, func(t *testing.T) {
				e, newRules, _, expectedRulesVersion := setupThenEmpty(t)
				e.test(t, StrongRead, newRules, expectedRulesVersion)
				e.test(t, StrongRead, newRules, expectedRulesVersion)
			})
			t.Run(`By Requesting Version`, func(t *testing.T) {
				e, newRules, _, expectedRulesVersion := setupThenEmpty(t)
				e.test(t, expectedRulesVersion.Predicates, newRules, expectedRulesVersion)
			})
			t.Run(`By Cache Expiry`, func(t *testing.T) {
				e, newRules, oldRulesVersion, expectedRulesVersion := setupThenEmpty(t)
				// Test cache is working and still returning the old value.
				e.tc.Add(refreshInterval / 2)
				e.test(t, rules.StartingEpoch, e.rs, oldRulesVersion)

				e.tc.Add(refreshInterval)

				e.test(t, rules.StartingEpoch, newRules, expectedRulesVersion)
				e.test(t, rules.StartingEpoch, newRules, expectedRulesVersion)
			})
		})
		t.Run(`Then Non-Empty`, func(t *testing.T) {
			setupThenNonEmpty := func(t *testing.T) (*nonEmptyEnv, []*rules.Entry, rules.Version, rules.Version) {
				t.Helper()
				e := setupInitiallyNonEmpty(t)
				newRules := []*rules.Entry{
					// Mark an existing rule inactive.
					e.ruleOne.WithActive(false).
						WithLastUpdateTime(e.reference.Add(time.Hour)).
						WithPredicateLastUpdateTime(e.reference.Add(time.Hour)).
						Build(),
					// Make a non-predicate change on an active rule.
					e.ruleTwo.
						WithBug(bugs.BugID{System: "monorail", ID: "project/123"}).
						WithLastUpdateTime(e.reference.Add(time.Hour)).
						Build(),
					// Make an existing rule active.
					e.ruleThree.WithActive(true).
						WithLastUpdateTime(e.reference.Add(time.Hour)).
						WithPredicateLastUpdateTime(e.reference.Add(time.Hour)).
						Build(),
					// Add a new active rule.
					rules.NewRule(103).
						WithPredicateLastUpdateTime(e.reference.Add(time.Hour)).
						WithLastUpdateTime(e.reference.Add(time.Hour)).
						Build(),
					// Add a new inactive rule.
					rules.NewRule(104).WithActive(false).
						WithPredicateLastUpdateTime(e.reference.Add(2 * time.Hour)).
						WithLastUpdateTime(e.reference.Add(3 * time.Hour)).
						Build(),
				}
				err := rules.SetForTesting(e.ctx, t, newRules)
				assert.Loosely(t, err, should.BeNil)

				oldRulesVersion := e.expectedRulesVersion
				expectedRulesVersion := rules.Version{
					Total:      e.reference.Add(3 * time.Hour),
					Predicates: e.reference.Add(2 * time.Hour),
				}
				return e, newRules, oldRulesVersion, expectedRulesVersion
			}

			t.Run(`By Strong Read`, func(t *testing.T) {
				e, newRules, _, expectedRulesVersion := setupThenNonEmpty(t)
				e.test(t, StrongRead, newRules, expectedRulesVersion)
				e.test(t, StrongRead, newRules, expectedRulesVersion)
			})
			t.Run(`By Forced Eviction`, func(t *testing.T) {
				e, newRules, _, expectedRulesVersion := setupThenNonEmpty(t)
				e.test(t, expectedRulesVersion.Predicates, newRules, expectedRulesVersion)
			})
			t.Run(`By Cache Expiry`, func(t *testing.T) {
				e, newRules, oldRulesVersion, expectedRulesVersion := setupThenNonEmpty(t)
				// Test cache is working and still returning the old value.
				e.tc.Add(refreshInterval / 2)
				e.test(t, rules.StartingEpoch, e.rs, oldRulesVersion)

				e.tc.Add(refreshInterval)

				e.test(t, rules.StartingEpoch, newRules, expectedRulesVersion)
				e.test(t, rules.StartingEpoch, newRules, expectedRulesVersion)
			})
		})
	})
}

func sortRulesByPredicateLastUpdated(rs []*rules.Entry) []*rules.Entry {
	result := make([]*rules.Entry, len(rs))
	copy(result, rs)
	sort.Slice(result, func(i, j int) bool {
		if result[i].PredicateLastUpdateTime.Equal(result[j].PredicateLastUpdateTime) {
			return result[i].RuleID < result[j].RuleID
		}
		return result[i].PredicateLastUpdateTime.After(result[j].PredicateLastUpdateTime)
	})
	return result
}
