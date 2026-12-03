package wait

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Muriano/OctoGuard/internal/gh"
	"github.com/Muriano/OctoGuard/internal/ref"
)

func check(name, status, conclusion string) gh.Check {
	return gh.Check{Name: name, Kind: "check_run", Status: status, Conclusion: conclusion}
}

func done(name, conclusion string) gh.Check { return check(name, "completed", conclusion) }

func TestChecksGreen_NoRequiredChecksUsesAll(t *testing.T) {
	for _, tc := range []struct {
		name   string
		checks []gh.Check
		met    bool
	}{
		{"all success", []gh.Check{done("a", "success"), done("b", "success")}, true},
		{"one still running", []gh.Check{done("a", "success"), check("b", "in_progress", "")}, false},
		{"one queued", []gh.Check{check("a", "queued", "")}, false},
		// No check reported yet: CI may not have registered them (#38).
		{"no checks at all", []gh.Check{}, false},
	} {
		cur := Snapshot{Checks: tc.checks}
		if met, _ := Evaluate(ChecksGreen, cur, cur, time.Time{}); met != tc.met {
			t.Errorf("%s: met = %t, want %t", tc.name, met, tc.met)
		}
		if Failed(ChecksGreen, cur) {
			t.Errorf("%s: Failed = true", tc.name)
		}
	}
}

func TestChecksDone_NoChecksIsNotMet(t *testing.T) {
	cur := Snapshot{Checks: []gh.Check{}}
	if met, _ := Evaluate(ChecksDone, cur, cur, time.Time{}); met {
		t.Error("checks-done met with no checks reported")
	}
}

func TestChecksGreen_RequiredOnly(t *testing.T) {
	cur := Snapshot{
		Checks:   []gh.Check{done("ci", "success"), done("optional", "failure")},
		Required: []string{"ci"},
	}
	if met, _ := Evaluate(ChecksGreen, cur, cur, time.Time{}); !met {
		t.Error("a failing non-required check must not block checks-green")
	}
	if Failed(ChecksGreen, cur) {
		t.Error("a failing non-required check must not fail checks-green")
	}
	missing := Snapshot{Checks: []gh.Check{done("ci", "success")}, Required: []string{"ci", "lint"}}
	if met, _ := Evaluate(ChecksGreen, missing, missing, time.Time{}); met {
		t.Error("a required check that has not reported yet must keep checks-green pending")
	}
}

func TestChecksGreen_SkippedNeutralCount(t *testing.T) {
	for _, required := range [][]string{nil, {"a", "b", "c"}} {
		cur := Snapshot{
			Checks:   []gh.Check{done("a", "success"), done("b", "skipped"), done("c", "neutral")},
			Required: required,
		}
		if met, _ := Evaluate(ChecksGreen, cur, cur, time.Time{}); !met {
			t.Errorf("required=%v: skipped and neutral must count as green", required)
		}
	}
}

func TestChecksGreen_FailureReturnsFailed(t *testing.T) {
	for _, conclusion := range []string{"failure", "cancelled", "timed_out"} {
		cur := Snapshot{Checks: []gh.Check{done("a", "success"), done("b", conclusion), check("c", "in_progress", "")}}
		if met, _ := Evaluate(ChecksGreen, cur, cur, time.Time{}); met {
			t.Errorf("%s: met = true", conclusion)
		}
		if !Failed(ChecksGreen, cur) {
			t.Errorf("%s: Failed = false, want true", conclusion)
		}
	}
	// A commit status in "error" is mapped to failure by gh.
	cur := Snapshot{Checks: []gh.Check{{Name: "ext", Kind: "status", Status: "completed", Conclusion: "failure"}}}
	if !Failed(ChecksGreen, cur) {
		t.Error("failing commit status: Failed = false")
	}
	if Failed(ChecksDone, cur) {
		t.Error("checks-done never fails")
	}
}

func TestChecksDone(t *testing.T) {
	for _, tc := range []struct {
		checks []gh.Check
		met    bool
	}{
		{[]gh.Check{done("a", "failure"), done("b", "success")}, true},
		{[]gh.Check{done("a", "success"), check("b", "queued", "")}, false},
		{[]gh.Check{done("a", "success"), check("b", "in_progress", "")}, false},
		{[]gh.Check{{Name: "s", Kind: "status", Status: "pending"}}, false},
	} {
		cur := Snapshot{Checks: tc.checks}
		if met, _ := Evaluate(ChecksDone, cur, cur, time.Time{}); met != tc.met {
			t.Errorf("%v: met = %t, want %t", tc.checks, met, tc.met)
		}
	}
}

func TestEvaluate_Events(t *testing.T) {
	base := Snapshot{
		State: "open", Labels: []string{"bug"},
		Comments: []Item{{ID: 1, User: "a"}}, Reviews: []Item{{ID: 1, User: "a", State: "COMMENTED"}},
	}
	withComment := base
	withComment.Comments = []Item{{ID: 1, User: "a"}, {ID: 2, User: "b"}}
	withReview := base
	withReview.Reviews = []Item{{ID: 1, User: "a", State: "COMMENTED"}, {ID: 2, User: "b", State: "APPROVED"}}
	labeled := base
	labeled.Labels = []string{"bug", "ready"}
	unlabeled := base
	unlabeled.Labels = []string{}
	closed := base
	closed.State = "closed"
	merged := closed
	merged.Merged = true

	for _, tc := range []struct {
		name string
		cond Condition
		cur  Snapshot
		met  bool
	}{
		{"no comment", Comment, base, false},
		{"new comment", Comment, withComment, true},
		{"new review", Review, withReview, true},
		{"comment is not a review", Review, withComment, false},
		{"label added", Labeled, labeled, true},
		{"label removed", Labeled, unlabeled, false},
		{"unchanged", Changed, base, false},
		{"label removed is a change", Changed, unlabeled, true},
		{"closed", Closed, closed, true},
		{"open", Closed, base, false},
		{"merged", Merged, merged, true},
		{"closed without merge", Merged, closed, false},
	} {
		if met, changes := Evaluate(tc.cond, base, tc.cur, time.Time{}); met != tc.met {
			t.Errorf("%s: met = %t, want %t (changes %v)", tc.name, met, tc.met, changes)
		}
	}
	_, changes := Evaluate(Closed, base, merged, time.Time{})
	if len(changes) != 2 || changes[0] != (Change{Kind: "state", From: "open", To: "closed"}) || changes[1].Kind != "merged" {
		t.Errorf("changes = %+v", changes)
	}
}

func TestEvaluate_RunDone(t *testing.T) {
	prev := Snapshot{RunStatus: "in_progress"}
	cur := Snapshot{RunStatus: "completed", Conclusion: "failure"}
	met, changes := Evaluate(Done, prev, cur, time.Time{})
	if !met || len(changes) != 1 || changes[0].To != "completed" {
		t.Errorf("met = %t, changes = %+v", met, changes)
	}
	if met, _ := Evaluate(Done, prev, prev, time.Time{}); met {
		t.Error("in_progress run: met = true")
	}
}

func TestParseCondition(t *testing.T) {
	if c, err := ParseCondition(ref.PR, "checks-green"); err != nil || c != ChecksGreen {
		t.Errorf("pr checks-green: %q, %v", c, err)
	}
	for _, tc := range []struct {
		kind ref.Kind
		s    string
	}{{ref.Issue, "merged"}, {ref.Run, "closed"}, {ref.PR, "labeled"}, {ref.PR, "nope"}} {
		if _, err := ParseCondition(tc.kind, tc.s); !errors.Is(err, ref.ErrUsage) {
			t.Errorf("%s %s: err = %v, want usage error", tc.kind, tc.s, err)
		}
	}
}

func TestBuildSnapshot(t *testing.T) {
	s, err := BuildSnapshot(map[gh.Resource]json.RawMessage{
		gh.PR: json.RawMessage(`{"pull":{"state":"closed","merged":true,"labels":[{"name":"z"},{"name":"a"}]},
			"reviews":[{"id":7,"state":"APPROVED","user":{"login":"r"}}],
			"checks":{"head_sha":"x","checks":[{"name":"ci","status":"completed","conclusion":"success"}]}}`),
		gh.Comments:       json.RawMessage(`[{"id":3,"user":null}]`),
		gh.RequiredChecks: json.RawMessage(`{"base":"main","contexts":["ci"]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.State != "closed" || !s.Merged || len(s.Labels) != 2 || s.Labels[0] != "a" ||
		len(s.Reviews) != 1 || s.Reviews[0].User != "r" || len(s.Comments) != 1 ||
		len(s.Checks) != 1 || len(s.Required) != 1 {
		t.Errorf("snapshot = %+v", s)
	}
}

func TestChanged_MergeableState(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		met      bool
	}{
		{"blocked", "clean", true},
		{"clean", "dirty", true},
		{"unknown", "clean", false}, // GitHub was still computing it
		{"", "clean", false},
		{"clean", "unknown", false},
		{"clean", "clean", false},
	} {
		prev, cur := Snapshot{State: "open", MergeableState: tc.from}, Snapshot{State: "open", MergeableState: tc.to}
		met, changes := Evaluate(Changed, prev, cur, time.Time{})
		if met != tc.met {
			t.Errorf("%q -> %q: met = %t, want %t (%v)", tc.from, tc.to, met, tc.met, changes)
		}
	}
}

func TestBuildSnapshot_MergeableState(t *testing.T) {
	s, err := BuildSnapshot(map[gh.Resource]json.RawMessage{
		gh.PR: json.RawMessage(`{"pull":{"state":"open","mergeable_state":"clean"},"reviews":[],"checks":{"checks":[]}}`),
	})
	if err != nil || s.MergeableState != "clean" {
		t.Fatalf("MergeableState = %q, %v", s.MergeableState, err)
	}
}

func TestFeedback(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	prev := Snapshot{
		Reviews:  []Item{{ID: 1, User: "a", State: "COMMENTED", At: t0}},
		Comments: []Item{{ID: 1, User: "a", At: t0}},
	}
	with := func(reviews, comments []Item) Snapshot {
		return Snapshot{Reviews: append(slices.Clone(prev.Reviews), reviews...), Comments: append(slices.Clone(prev.Comments), comments...)}
	}
	later := t0.Add(time.Minute)
	for _, tc := range []struct {
		name string
		cur  Snapshot
		want int
	}{
		{"nothing new", prev, 0},
		{"changes requested", with([]Item{{ID: 2, User: "b", State: "CHANGES_REQUESTED", At: later}}, nil), 1},
		{"approved", with([]Item{{ID: 2, User: "b", State: "APPROVED", At: later}}, nil), 1},
		{"commented", with([]Item{{ID: 2, User: "b", State: "COMMENTED", At: later}}, nil), 1},
		{"pending", with([]Item{{ID: 2, User: "b", State: "PENDING"}}, nil), 0},
		{"dismissed", with([]Item{{ID: 2, User: "b", State: "DISMISSED", At: later}}, nil), 0},
		{"human comment", with(nil, []Item{{ID: 2, User: "b", At: later}}), 1},
		{"bot comment", with(nil, []Item{{ID: 2, User: "ci[bot]", Bot: true, At: later}}), 0},
	} {
		if got := Feedback(prev, tc.cur, time.Time{}); len(got) != tc.want {
			t.Errorf("%s: feedback = %+v, want %d", tc.name, got, tc.want)
		}
	}
	// A review already in the first snapshot counts when it is after since.
	cur := with([]Item{{ID: 2, User: "b", State: "APPROVED", At: later}}, nil)
	if got := Feedback(cur, cur, t0.Add(time.Second)); len(got) != 1 || got[0] != (Change{Kind: "review", Name: "b", To: "APPROVED"}) {
		t.Errorf("review after since: feedback = %+v", got)
	}
	if got := Feedback(cur, cur, later.Add(time.Second)); len(got) != 0 {
		t.Errorf("review before since: feedback = %+v", got)
	}
}

func TestEvaluate_Since(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	s := Snapshot{
		Reviews:  []Item{{ID: 1, User: "a", State: "APPROVED", At: t0}},
		Comments: []Item{{ID: 1, User: "a", At: t0}},
	}
	for _, cond := range []Condition{Review, Comment, Changed} {
		if met, _ := Evaluate(cond, s, s, t0.Add(-time.Minute)); !met {
			t.Errorf("%s: item after since in the first snapshot: met = false", cond)
		}
		if met, _ := Evaluate(cond, s, s, t0.Add(time.Minute)); met {
			t.Errorf("%s: item before since: met = true", cond)
		}
	}
}

func TestBuildSnapshot_ItemTimesAndBots(t *testing.T) {
	s, err := BuildSnapshot(map[gh.Resource]json.RawMessage{
		gh.Reviews: json.RawMessage(`[{"id":1,"state":"APPROVED","submitted_at":"2026-12-03T10:00:00Z","user":{"login":"r","type":"User"}}]`),
		gh.Comments: json.RawMessage(`[{"id":2,"created_at":"2026-12-03T10:01:00Z","user":{"login":"ci[bot]","type":"Bot"}},
			{"id":3,"created_at":"2026-12-03T10:02:00Z","user":{"login":"h"}}]`),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	if !s.Reviews[0].At.Equal(want) || s.Reviews[0].Bot || !s.Comments[0].Bot || s.Comments[1].Bot ||
		!s.Comments[1].At.Equal(want.Add(2*time.Minute)) {
		t.Errorf("snapshot = %+v", s)
	}
}
