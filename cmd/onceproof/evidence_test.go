//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

const (
	parent = "TestReplay"
	first  = parent + "/normal_run"
	retry  = parent + "/crash_after_response_1"
)

func events() []event {
	return []event{
		{Action: "start"},
		{Action: "run", Test: parent},
		{Action: "run", Test: first},
		{Action: "attr", Test: first, Key: "onceproof.v1.phase", Value: "baseline"},
		{Action: "pass", Test: first},
		{Action: "attr", Test: parent, Key: "onceproof.v1.replays", Value: "1"},
		{Action: "run", Test: retry},
		{Action: "attr", Test: retry, Key: "onceproof.v1.phase", Value: "after_response"},
		{Action: "pass", Test: retry},
		{Action: "pass", Test: parent},
		{Action: "pass"},
	}
}

func encode(t *testing.T, pkg string, events ...event) []byte {
	t.Helper()
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	for _, e := range events {
		e.Package = pkg
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	return out.Bytes()
}

func TestRejectIncomplete(t *testing.T) {
	const pkg = "shop/checkout"
	good := events()
	full := encode(t, pkg, good...)
	prefix := encode(t, pkg, good[:5]...)
	other := encode(t, "shop/refund", good...)
	replace := func(i int, e event) []byte {
		changed := slices.Clone(good)
		changed[i] = e
		return encode(t, pkg, changed...)
	}
	insert := func(i int, e event) []byte {
		return encode(t, pkg, slices.Insert(slices.Clone(good), i, e)...)
	}
	plan := func(v string) []byte {
		return replace(5, event{Action: "attr", Test: parent, Key: "onceproof.v1.replays", Value: v})
	}
	phase := func(v string) []byte {
		return replace(7, event{Action: "attr", Test: retry, Key: "onceproof.v1.phase", Value: v})
	}
	for _, tc := range []struct {
		name            string
		raw             []byte
		exit            int
		require, reason string
	}{
		{"no tests", encode(t, pkg, good[0], good[10]), 0, "", "no matching parent"},
		{"parent skipped", encode(t, pkg, good[0], good[1], event{Action: "skip", Test: parent}, good[10]), 0, "", "parent test skipped"},
		{"parent only", encode(t, pkg, good[0], good[1], good[9], good[10]), 0, "", "no onceproof"},
		{"interleaved packages", bytes.Join([][]byte{prefix, other, full[len(prefix):]}, nil), 0, "", "unexpected"},
		{"child borrowed from refund", bytes.Join([][]byte{prefix, encode(t, "shop/refund", good[5:9]...), encode(t, pkg, good[9:]...)}, nil), 0, "", "unexpected"},
		{"checkout omitted replay refund passed", append(encode(t, pkg, good[:6]...), append(encode(t, pkg, good[9:]...), other...)...), 0, "", "unexpected"},
		{"missing planned sibling", plan("2"), 0, "", "all planned"},
		{"premature plan", encode(t, pkg, slices.Insert(slices.Delete(slices.Clone(good), 5, 6), 2, good[5])...), 0, "", "unexpected"},
		{"late plan", encode(t, pkg, slices.Insert(slices.Delete(slices.Clone(good), 5, 6), 8, good[5])...), 0, "", "unexpected"},
		{"unexpected resume", insert(2, event{Action: "cont", Test: parent}), 0, "", "unexpected"},
		{"parallel replay", insert(8, event{Action: "pause", Test: retry}), 0, "", "unexpected"},
		{"duplicate plan", insert(6, good[5]), 0, "", "unexpected"},
		{"zero replays", encode(t, pkg, good[0], good[1], good[2], good[3], good[4], event{Action: "attr", Test: parent, Key: "onceproof.v1.replays", Value: "0"}, good[9], good[10]), 0, "", "at least one"},
		{"count syntax", plan("+1"), 0, "", "unexpected"},
		{"duplicate role", insert(8, good[7]), 0, "", "unexpected"},
		{"missing role", replace(7, event{Action: "attr", Test: retry, Key: "build", Value: "ok"}), 0, "", "every scheduled"},
		{"wrong first phase", replace(3, event{Action: "attr", Test: first, Key: "onceproof.v1.phase", Value: "after_work"}), 0, "", "unexpected"},
		{"second baseline", phase("baseline"), 0, "", "unexpected"},
		{"unknown phase", phase("future"), 0, "", "unexpected"},
		{"pair without plan", encode(t, pkg, append(good[:5:5], good[6], event{Action: "attr", Test: retry, Key: "onceproof.v1.phase", Value: "concurrent"})...), 0, "", "unexpected"},
		{"foreign version", replace(7, event{Action: "attr", Test: retry, Key: "onceproof.v2.phase", Value: "after_response"}), 0, "", "unexpected"},
		{"unsupported issue", insert(8, event{Action: "attr", Test: retry, Key: "onceproof.v1.issue", Value: "private"}), 0, "", "unexpected"},
		{"orphaned attribute", insert(9, good[7]), 0, "", "unexpected"},
		{"passed despite issue", insert(8, event{Action: "attr", Test: retry, Key: "onceproof.v1.issue", Value: "extra_effect"}), 0, "", "every scheduled"},
		{"skipped replay", replace(8, event{Action: "skip", Test: retry}), 0, "", "every scheduled"},
		{"missing requested child", full, 0, "crash_after_charge", "required replay absent"},
		{"baseline is not replay", full, 0, "normal_run", "required replay absent"},
		{"empty", nil, 0, "", "unfinished"},
		{"malformed", append(bytes.Clone(full), []byte("{oops")...), 0, "", "invalid Go test JSON"},
		{"pending skip with no verdict", encode(t, pkg, append(good[:8:8], event{Action: "attr", Test: retry, Key: "onceproof.v1.issue", Value: "unreachable_response"})...), 0, "", "unfinished"},
		{"missing end", encode(t, pkg, good[:10]...), 0, "", "unfinished"},
		{"trailing event", append(bytes.Clone(full), other...), 0, "", "unexpected"},
		{"premature termination", insert(8, good[10]), 0, "", "unexpected"},
		{"duplicate child", insert(9, good[6]), 0, "", "unexpected"},
		{"duplicate parent result", insert(10, good[9]), 0, "", "unexpected"},
		{"wrong parent", insert(2, event{Action: "run", Test: "TestReplayOther"}), 0, "", "unexpected"},
		{"unexpected action", insert(1, event{Action: "unknown"}), 0, "", "unexpected"},
		{"nonzero exit", full, 1, "", "passing parent"},
		{"failed build in package", encode(t, pkg, event{Action: "fail", FailedBuild: pkg}), 1, "", "fix the build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := summary{Test: parent}

			got := s.evaluate(tc.raw, tc.exit, tc.require)

			if got != 2 || s.Status == "pass" || !strings.Contains(s.Reason, tc.reason) {
				t.Fatalf("exit %d, want incomplete evidence (%s), got %+v", got, tc.reason, s)
			}
		})
	}
}

func TestParallelParent(t *testing.T) {
	trace := slices.Insert(events(), 2, event{Action: "pause", Test: parent}, event{Action: "cont", Test: parent})
	s := summary{Test: parent}

	code := s.evaluate(encode(t, "shop/checkout", trace...), 0, "crash_after_response_1")

	if code != 0 || s.Status != "pass" || s.Package != "shop/checkout" {
		t.Fatalf("exit %d, summary %+v", code, s)
	}
}

func TestCombinedIssues(t *testing.T) {
	ev := events()
	for i := 8; i <= 10; i++ {
		ev[i].Action = "fail"
	}
	for _, problem := range []string{"extra_effect", "check_failed", "extra_effect"} {
		ev = slices.Insert(ev, 8, event{Action: "attr", Test: retry, Key: "onceproof.v1.issue", Value: problem})
	}
	raw := encode(t, "shop", ev...)
	s := summary{Test: parent}

	got := s.evaluate(raw, 1, "")

	c := s.Cases["crash_after_response_1"]
	if got != 1 || s.Status != "fail" || c == nil || c.Phase != "after_response" || c.Status != "fail" || !slices.Equal(c.Issues, []string{"check_failed", "extra_effect"}) {
		t.Fatalf("exit %d, case %+v, summary %+v", got, c, s)
	}
}

func TestCaptureLimit(t *testing.T) {
	var data capture
	noise := bytes.Repeat([]byte("x"), limit)
	for _, chunk := range [][]byte{noise, noise, noise} {
		if n, err := data.Write(chunk); n != limit || err != nil {
			t.Fatalf("did not drain output: %d, %v", n, err)
		}
	}
	s := summary{Test: parent}

	got := s.evaluate(data, 0, "")

	if got != 2 || len(data) != limit+1 || !strings.Contains(s.Reason, "4 MiB") {
		t.Fatalf("exit %d, %d bytes, %+v", got, len(data), s)
	}
}

func TestMissingAndMalformedEvents(t *testing.T) {
	stream := events()
	rng := rand.New(rand.NewPCG(9, 42))
	for i := range stream {
		prefix := encode(t, "shop", stream[:i]...)
		suffix := encode(t, "shop", stream[i+1:]...)
		bad := make([]byte, 1+rng.IntN(64))
		for k := 1; k < len(bad); k++ {
			bad[k] = byte(rng.Uint32())
		}
		for _, line := range [][]byte{nil, append(bad, '\n')} {
			raw := bytes.Join([][]byte{prefix, line, suffix}, nil)
			s := summary{Test: parent}

			code := s.evaluate(raw, 0, "")

			if code != 2 || s.Status != "incomplete" {
				t.Fatalf("accepted damaged event %d: exit %d, %+v", i, code, s)
			}
		}
	}
}

func TestConcurrent(t *testing.T) {
	ev := events()
	for i := 6; i <= 8; i++ {
		ev[i].Test = parent + "/concurrent_deliveries"
	}
	ev[7].Value = "concurrent"
	s := summary{Test: parent}
	var out bytes.Buffer

	code := s.evaluate(encode(t, "shop", ev...), 0, "concurrent_deliveries")
	err := s.write(&out, false)

	if err != nil || code != 0 || strings.Contains(out.String(), "go test") {
		t.Fatalf("exit %d, err %v: %s", code, err, &out)
	}
	for _, want := range []string{"pass TestReplay", "concurrent_deliveries", "normal_run"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, &out)
		}
	}
}

func TestSameParentAcrossPackages(t *testing.T) {
	trace := events()
	bare := slices.DeleteFunc(slices.Clone(trace), func(e event) bool { return e.Action == "attr" })
	checkout := encode(t, "shop/checkout", bare...)
	refund := encode(t, "shop/refund", trace...)
	combined := bytes.Join([][]byte{
		encode(t, "shop/checkout", bare[:2]...),
		refund,
		encode(t, "shop/checkout", bare[2:]...),
	}, nil)
	for _, tc := range []struct {
		name   string
		raw    []byte
		code   int
		reason string
	}{
		{"checkout has the names alone", checkout, 2, "no onceproof"},
		{"refund exercised its replay", refund, 0, ""},
		{"refund cannot cover checkout", combined, 2, "unexpected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := summary{Test: parent}

			got := s.evaluate(tc.raw, 0, "crash_after_response_1")

			if got != tc.code || (tc.code == 0 && s.Package != "shop/refund") || (s.Status == "pass") != (tc.code == 0) || !strings.Contains(s.Reason, tc.reason) {
				t.Fatalf("exit %d, want %d (%s): %+v", got, tc.code, tc.reason, s)
			}
		})
	}
}
