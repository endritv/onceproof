//go:build unix

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

type summary struct {
	Package string             `json:"package,omitempty"`
	Test    string             `json:"test"`
	Status  string             `json:"status"`
	Reason  string             `json:"reason,omitempty"`
	Planned int                `json:"planned"`
	Cases   map[string]*result `json:"cases,omitempty"`
	Rerun   string             `json:"rerun"`
}

type result struct {
	Status string   `json:"status"`
	Phase  string   `json:"phase,omitempty"`
	Issues []string `json:"issues,omitempty"`
}

type event struct{ Action, Package, Test, FailedBuild, Key, Value string }

type stream struct {
	*summary
	terminal, parent, active string
	planSeen                 bool
}

func (s *summary) finish(status, reason string, code int) int {
	s.Status, s.Reason = status, reason
	return code
}

func (s *summary) evaluate(raw []byte, exit int, required string) int {
	if len(raw) > limit {
		return s.finish("incomplete", "test output exceeded 4 MiB", 2)
	}
	s.Cases = make(map[string]*result)
	p := stream{summary: s}
	scan := bufio.NewScanner(bytes.NewReader(raw))
	scan.Buffer(nil, limit)
	for scan.Scan() {
		var e event
		if json.Unmarshal(scan.Bytes(), &e) != nil {
			return s.finish("incomplete", "invalid Go test JSON", 2)
		}
		if e.Action == "build-fail" || e.FailedBuild != "" {
			return s.finish("build_error", "fix the build first", 2)
		}
		if !p.accept(e) {
			return s.finish("incomplete", "unexpected Go test event or onceproof attribute", 2)
		}
	}
	if scan.Err() != nil || p.active != "" || p.parent == "run" || p.terminal == "" {
		return s.finish("incomplete", "unfinished test stream", 2)
	}
	if exit == 1 && p.terminal == "fail" && p.parent == "fail" {
		return s.finish("fail", "inspect the full parent failure", 1)
	}
	if exit == 0 && p.parent == "" {
		return s.finish("incomplete", "no matching parent in this package", 2)
	}
	if p.parent == "skip" {
		return s.finish("incomplete", "parent test skipped", 2)
	}
	if exit != 0 || p.terminal != "pass" || p.parent != "pass" {
		return s.finish("incomplete", "expected one passing parent and package", 2)
	}
	if !p.planSeen {
		return s.finish("incomplete", "no onceproof v1 plan, select a retry test and use a library version with v1 events", 2)
	}
	if s.Planned < 1 || s.Planned != len(s.Cases)-1 {
		return s.finish("incomplete", "expected at least one replay and all planned children", 2)
	}
	for _, c := range s.Cases {
		if c.Status != "pass" || c.Phase == "" || len(c.Issues) > 0 {
			return s.finish("incomplete", "expected a passing baseline and every scheduled replay", 2)
		}
	}
	if required != "" && (s.Cases[required] == nil || s.Cases[required].Phase == "baseline") {
		return s.finish("incomplete", "required replay absent", 2)
	}
	return s.finish("pass", "", 0)
}

func (p *stream) accept(e event) bool {
	if p.terminal != "" {
		return false
	}
	if e.Action == "build-output" {
		return p.Package == ""
	}
	if p.Package == "" {
		p.Package = e.Package
		return p.Package != "" && e.Action == "start" && e.Test == ""
	}
	if e.Package != p.Package {
		return false
	}
	name := ""
	if e.Test != "" && e.Test != p.Test {
		var child bool
		name, child = strings.CutPrefix(e.Test, p.Test+"/")
		if !child || !childName.MatchString(name) || p.parent != "run" {
			return false
		}
	}
	switch e.Action {
	case "run":
		if e.Test == p.Test && p.parent == "" {
			p.parent = "run"
			return true
		}
		if name == "" || p.active != "" || p.Cases[name] != nil {
			return false
		}
		p.active = name
		p.Cases[name] = &result{Status: "run"}
	case "pass", "skip", "fail":
		if name != p.active {
			return false
		}
		switch {
		case e.Test == "":
			p.terminal = e.Action
		case name == "" && p.parent == "run":
			p.parent = e.Action
		case name != "":
			p.Cases[name].Status = e.Action
			p.active = ""
		default:
			return false
		}
	case "attr":
		if e.Test == "" || p.parent != "run" || name != p.active {
			return false
		}
		return p.attribute(name, e.Key, e.Value)
	case "pause":
		if e.Test != p.Test || p.parent != "run" || p.active != "" {
			return false
		}
		p.parent = "pause"
	case "cont":
		if e.Test != p.Test || p.parent != "pause" {
			return false
		}
		p.parent = "run"
	case "output":
	default:
		return false
	}
	return true
}

func (p *stream) attribute(name, key, value string) bool {
	c := p.Cases[name]
	switch key {
	case "onceproof.v1.replays":
		n, err := strconv.Atoi(value)
		if c != nil || p.planSeen || len(p.Cases) != 1 || err != nil || n < 0 || strconv.Itoa(n) != value {
			return false
		}
		p.Planned, p.planSeen = n, true
	case "onceproof.v1.phase":
		if c == nil || c.Phase != "" || (value == "baseline") != (len(p.Cases) == 1) {
			return false
		}
		switch value {
		case "baseline", "after_work", "after_response":
		case "concurrent":
			if p.Planned != 1 {
				return false
			}
		default:
			return false
		}
		c.Phase = value
	case "onceproof.v1.issue":
		if c == nil || !slices.Contains([]string{"extra_effect", "missing_effect", "unreachable_response", "check_failed", "state_drift"}, value) {
			return false
		}
		if !slices.Contains(c.Issues, value) {
			c.Issues = append(c.Issues, value)
			slices.Sort(c.Issues)
		}
	default:
		return key != "" && !strings.HasPrefix(key, "onceproof.")
	}
	return true
}
