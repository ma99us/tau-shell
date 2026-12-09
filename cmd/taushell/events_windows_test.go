//go:build windows

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Events the host emits that the frontend deliberately does not subscribe to.
var unsubscribedEvents = map[string]string{
	// The model menu reloads on open and polls while probing, so it needs no push.
	"models-updated": "model menu polls instead",
}

var (
	goEmitCall      = regexp.MustCompile(`(?:\bemit|\bemitEvent|EventsEmit)\((?:[\w.]+\.ctx,\s*)?("[a-z0-9-]+"|[A-Za-z_]\w*)`)
	goStringConst   = regexp.MustCompile(`\b([A-Za-z_]\w*)\s*=\s*"([a-z0-9-]+)"`)
	frontendOnCall  = regexp.MustCompile(`\bEventsOn(?:Multiple|ce)?\(\s*["']([a-z0-9-]+)["']`)
	frontendOffCall = regexp.MustCompile(`\bEventsOff\(\s*["']([a-z0-9-]+)["']`)
)

// Go and the hand-written frontend agree on event names only by convention;
// a renamed or dropped event fails silently at run time, so check both sides.
func TestHostEventsMatchFrontendSubscriptions(t *testing.T) {
	goSources := readSources(t, ".", func(name string) bool {
		return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && name != "smoke_windows.go"
	})
	constants := map[string]string{}
	for _, source := range goSources {
		for _, match := range goStringConst.FindAllStringSubmatch(source, -1) {
			constants[match[1]] = match[2]
		}
	}
	emitted := map[string]bool{}
	for _, source := range goSources {
		for _, match := range goEmitCall.FindAllStringSubmatch(source, -1) {
			argument := match[1]
			if strings.HasPrefix(argument, `"`) {
				emitted[strings.Trim(argument, `"`)] = true
				continue
			}
			if argument == "name" {
				continue // the generic emit helper passes its caller's name through
			}
			value, ok := constants[argument]
			if !ok {
				t.Errorf("event name %s is not a string constant; make it one so this test can check it", argument)
				continue
			}
			emitted[value] = true
		}
	}

	frontendSources := readSources(t, filepath.Join("..", "..", "frontend", "src"), func(name string) bool {
		return strings.HasSuffix(name, ".ts") || strings.HasSuffix(name, ".tsx")
	})
	subscribed := map[string]bool{}
	unsubscribed := map[string]bool{}
	for _, source := range frontendSources {
		for _, match := range frontendOnCall.FindAllStringSubmatch(source, -1) {
			subscribed[match[1]] = true
		}
		for _, match := range frontendOffCall.FindAllStringSubmatch(source, -1) {
			unsubscribed[match[1]] = true
		}
	}

	if len(emitted) == 0 || len(subscribed) == 0 {
		t.Fatalf("found %d emitted and %d subscribed events; the scan patterns no longer match the code", len(emitted), len(subscribed))
	}
	for _, name := range sortedKeys(emitted) {
		if !subscribed[name] && unsubscribedEvents[name] == "" {
			t.Errorf("host emits %q but the frontend never subscribes to it", name)
		}
		if subscribed[name] && unsubscribedEvents[name] != "" {
			t.Errorf("%q is now subscribed; remove it from unsubscribedEvents", name)
		}
	}
	for _, name := range sortedKeys(subscribed) {
		if !emitted[name] {
			t.Errorf("frontend subscribes to %q but the host never emits it", name)
		}
	}
	for _, name := range sortedKeys(unsubscribed) {
		if !subscribed[name] {
			t.Errorf("frontend unsubscribes from %q but never subscribes to it", name)
		}
	}
	for name := range unsubscribedEvents {
		if !emitted[name] {
			t.Errorf("unsubscribedEvents lists %q, which the host no longer emits", name)
		}
	}
}

func readSources(t *testing.T, dir string, include func(string) bool) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, entry := range entries {
		if entry.IsDir() || !include(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, string(data))
	}
	return sources
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
