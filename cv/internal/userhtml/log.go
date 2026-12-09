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

package userhtml

import (
	"context"
	"fmt"
	"strings"
	"time"

	bbutil "go.chromium.org/luci/buildbucket/protoutil"

	"go.chromium.org/luci/cv/internal/run"
	"go.chromium.org/luci/cv/internal/tryjob"
)

type uiLogEntry struct {
	runLog    *run.LogEntry
	tryjobLog *tryjob.ExecutionLogEntry

	// Context info to help render message
	run *run.Run
	cls []*run.RunCL

	// Pre-filtered tryjob info (populated according to caller's Buildbucket
	// realm read permissions).
	tryjobs             []*uiTryjob
	launchFailedMessage string
}

// newTryjobUILogEntry constructs a uiLogEntry for a tryjob.ExecutionLogEntry,
// filtering out tryjobs (and launch failure details) the caller does not have
// permission to view.
//
// Returns (nil, nil) if all tryjobs in a tryjob-specific log entry are
// filtered out.
func newTryjobUILogEntry(ctx context.Context, checker *tryjobReadChecker, tl *tryjob.ExecutionLogEntry, r *run.Run, cls []*run.RunCL) (*uiLogEntry, error) {
	entry := &uiLogEntry{
		tryjobLog: tl,
		run:       r,
		cls:       cls,
	}
	switch v := tl.GetKind().(type) {
	case *tryjob.ExecutionLogEntry_RequirementChanged_:
		return entry, nil
	case *tryjob.ExecutionLogEntry_TryjobsLaunched_:
		tjs, err := makeUITryjobsFromSnapshots(ctx, checker, v.TryjobsLaunched.GetTryjobs())
		if err != nil {
			return nil, err
		}
		if len(tjs) == 0 {
			return nil, nil
		}
		entry.tryjobs = tjs
		return entry, nil
	case *tryjob.ExecutionLogEntry_TryjobsReused_:
		tjs, err := makeUITryjobsFromSnapshots(ctx, checker, v.TryjobsReused.GetTryjobs())
		if err != nil {
			return nil, err
		}
		if len(tjs) == 0 {
			return nil, nil
		}
		entry.tryjobs = tjs
		return entry, nil
	case *tryjob.ExecutionLogEntry_TryjobsEnded_:
		tjs, err := makeUITryjobsFromSnapshots(ctx, checker, v.TryjobsEnded.GetTryjobs())
		if err != nil {
			return nil, err
		}
		if len(tjs) == 0 {
			return nil, nil
		}
		entry.tryjobs = tjs
		return entry, nil
	case *tryjob.ExecutionLogEntry_TryjobDiscarded_:
		tjs, err := makeUITryjobsFromSnapshots(ctx, checker, []*tryjob.ExecutionLogEntry_TryjobSnapshot{v.TryjobDiscarded.GetSnapshot()})
		if err != nil {
			return nil, err
		}
		if len(tjs) == 0 {
			return nil, nil
		}
		entry.tryjobs = tjs
		return entry, nil
	case *tryjob.ExecutionLogEntry_RetryDenied_:
		tjs, err := makeUITryjobsFromSnapshots(ctx, checker, v.RetryDenied.GetTryjobs())
		if err != nil {
			return nil, err
		}
		if len(tjs) == 0 {
			return nil, nil
		}
		entry.tryjobs = tjs
		return entry, nil
	case *tryjob.ExecutionLogEntry_TryjobsLaunchFailed_:
		var sb strings.Builder
		kept := 0
		for _, tj := range v.TryjobsLaunchFailed.GetTryjobs() {
			builder := tj.GetDefinition().GetBuildbucket().GetBuilder()
			allowed, err := checker.canReadBuilder(ctx, builder)
			if err != nil {
				return nil, err
			}
			if !allowed {
				continue
			}
			if kept > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString("* ")
			sb.WriteString(bbutil.FormatBuilderID(builder))
			sb.WriteString(": ")
			sb.WriteString(tj.GetReason())
			kept++
		}
		if kept == 0 {
			return nil, nil
		}
		entry.launchFailedMessage = sb.String()
		return entry, nil
	default:
		return nil, fmt.Errorf("unknown Tryjob execution log kind %T", v)
	}
}

func (ul *uiLogEntry) HasTryjobChips() bool {
	return len(ul.tryjobs) > 0
}

func (ul *uiLogEntry) Time() time.Time {
	switch {
	case ul.runLog != nil:
		return ul.runLog.GetTime().AsTime().UTC()
	case ul.tryjobLog != nil:
		return ul.tryjobLog.GetTime().AsTime().UTC()
	default:
		panic(fmt.Errorf("either Run Log or Tryjob Execution Log must be present"))
	}
}

func (ul *uiLogEntry) EventType() string {
	switch {
	case ul.runLog != nil:
		return runLogEventName(ul.runLog)
	case ul.tryjobLog != nil:
		return tryjobLogEventName(ul.tryjobLog)
	default:
		panic(fmt.Errorf("either Run Log or Tryjob Execution Log must be present"))
	}
}

func runLogEventName(rle *run.LogEntry) string {
	switch v := rle.GetKind().(type) {
	case *run.LogEntry_ConfigChanged_:
		return "Config Changed"
	case *run.LogEntry_Started_:
		return "Run Started"
	case *run.LogEntry_Created_:
		return "Run Created"
	case *run.LogEntry_TreeChecked_:
		return "Tree Status Check"
	case *run.LogEntry_Info_:
		return v.Info.Label
	case *run.LogEntry_AcquiredSubmitQueue_:
		return "Acquired Submit Queue"
	case *run.LogEntry_ReleasedSubmitQueue_:
		return "Released Submit Queue"
	case *run.LogEntry_Waitlisted_:
		return "Waiting For Submission"
	case *run.LogEntry_SubmissionFailure_:
		return "CL Submission Failed"
	case *run.LogEntry_ClSubmitted:
		return "CL Submission"
	case *run.LogEntry_RunEnded_:
		return "Run Ended"
	default:
		panic(fmt.Errorf("unknown Run log kind %T", v))
	}
}

func tryjobLogEventName(tle *tryjob.ExecutionLogEntry) string {
	switch v := tle.GetKind().(type) {
	case *tryjob.ExecutionLogEntry_RequirementChanged_:
		return "Tryjob Requirement Changed"
	case *tryjob.ExecutionLogEntry_TryjobsLaunched_:
		return "Tryjob Launched"
	case *tryjob.ExecutionLogEntry_TryjobsLaunchFailed_:
		return "Tryjob Launch Failure"
	case *tryjob.ExecutionLogEntry_TryjobsReused_:
		return "Tryjob Reused"
	case *tryjob.ExecutionLogEntry_TryjobsEnded_:
		return "Tryjob Ended"
	case *tryjob.ExecutionLogEntry_TryjobDiscarded_:
		return "Tryjob Discarded"
	case *tryjob.ExecutionLogEntry_RetryDenied_:
		return "Retry Denied"
	default:
		panic(fmt.Errorf("unknown Tryjob execution log kind %T", v))
	}
}

func (ul *uiLogEntry) Message() string {
	switch {
	case ul.runLog != nil:
		return ul.runLogMessage(ul.runLog)
	case ul.tryjobLog != nil:
		return ul.tryjobLogMessage(ul.tryjobLog)
	default:
		panic(fmt.Errorf("either Run Log or Tryjob Execution Log must be present"))
	}
}

func (ul *uiLogEntry) runLogMessage(rle *run.LogEntry) string {
	switch v := rle.GetKind().(type) {
	case *run.LogEntry_Info_:
		return v.Info.Message
	case *run.LogEntry_ClSubmitted:
		return StringifySubmissionSuccesses(ul.cls, v.ClSubmitted)
	case *run.LogEntry_SubmissionFailure_:
		return StringifySubmissionFailureReason(ul.cls, v.SubmissionFailure.Event)
	case *run.LogEntry_RunEnded_:
		// This assumes the status of a Run won't change after transitioning to
		// one of the terminal statuses. If the assumption is no longer valid.
		// End status and cancellation reason need to be stored explicitly in
		// the log entry.
		if ul.run.Status == run.Status_CANCELLED {
			switch len(ul.run.CancellationReasons) {
			case 0:
			case 1:
				return fmt.Sprintf("Run is cancelled. Reason: %s", ul.run.CancellationReasons[0])
			default:
				var sb strings.Builder
				sb.WriteString("Run is cancelled. Reasons:")
				for _, reason := range ul.run.CancellationReasons {
					sb.WriteRune('\n')
					sb.WriteString("  * ")
					sb.WriteString(strings.TrimSpace(reason))
				}
				return sb.String()
			}
		}
		return ""
	default:
		return ""
	}
}

func (ul *uiLogEntry) tryjobLogMessage(tle *tryjob.ExecutionLogEntry) string {
	switch v := tle.GetKind().(type) {
	case *tryjob.ExecutionLogEntry_RequirementChanged_:
		// TODO(yiwzhang): describe what has changed.
		return ""
	case *tryjob.ExecutionLogEntry_TryjobsLaunchFailed_:
		return ul.launchFailedMessage
	case *tryjob.ExecutionLogEntry_TryjobDiscarded_:
		return fmt.Sprintf("Reason: %s", v.TryjobDiscarded.GetReason())
	case *tryjob.ExecutionLogEntry_RetryDenied_:
		return fmt.Sprintf("Can't retry following tryjob(s) because %s", v.RetryDenied.GetReason())
	default:
		return ""
	}
}

func (ul *uiLogEntry) Tryjobs() []*uiTryjob {
	return ul.tryjobs
}
