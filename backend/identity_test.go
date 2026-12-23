package main

import (
	"errors"
	"log"
	"os"
	"strings"
	"testing"

	"kubebench/internal/store"
)

func TestSeedGroupMappingsOnceAndAudited(t *testing.T) {
	cfg := testConfig(t, map[string]string{
		"KUBEBENCH_AUTH_GROUP_MAPPINGS": `[{"group":"kb-admins","role":"admin"},{"group":"ops","role":"viewer","cluster":"prod"}]`,
	})
	st := openStore(t, cfg)
	for range 2 {
		if err := seedGroupMappings(cfg, st); err != nil {
			t.Fatal(err)
		}
	}
	mappings, _ := st.ListGroupMappings()
	if len(mappings) != 2 {
		t.Fatalf("mappings = %+v", mappings)
	}
	rows, _ := st.ListAudit(t.Context(), store.AuditQuery{Limit: 10, Action: "auth.mappings.seed"})
	if len(rows) != 1 || rows[0].Detail != `{"count":2}` {
		t.Fatalf("audit = %+v", rows)
	}
}

func TestSeedGroupMappingsRefusesInvalidOnes(t *testing.T) {
	cfg := testConfig(t, map[string]string{"KUBEBENCH_AUTH_GROUP_MAPPINGS": `[{"group":"ops","role":"viewer"}]`})
	err := seedGroupMappings(cfg, openStore(t, cfg))
	if cerr, ok := errors.AsType[*configError](err); !ok || cerr.key != "KUBEBENCH_AUTH_GROUP_MAPPINGS" {
		t.Fatalf("err = %v", err)
	}
}

// Changing KUBEBENCH_AUTH_GROUP_MAPPINGS after the seeding changes nothing
// in the database; the start logs a warning that names the configured
// mappings the database lacks. Removing the variable is a change too.
func TestSeedGroupMappingsWarnsAboutLaterChanges(t *testing.T) {
	const seed = `[{"group":"kb-admins","role":"admin"},{"group":"ops","role":"viewer","cluster":"prod"}]`
	cfg := testConfig(t, map[string]string{"KUBEBENCH_AUTH_GROUP_MAPPINGS": seed})
	st := openStore(t, cfg)
	var logs strings.Builder
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	start := func(mappings string) string {
		t.Helper()
		logs.Reset()
		c := testConfig(t, map[string]string{"KUBEBENCH_AUTH_GROUP_MAPPINGS": mappings})
		if err := seedGroupMappings(c, st); err != nil {
			t.Fatal(err)
		}
		return logs.String()
	}

	if out := start(seed); strings.Contains(out, "WARNING") {
		t.Fatalf("the seeding start warned: %s", out)
	}
	if out := start(seed); out != "" {
		t.Fatalf("an unchanged start logged %q", out)
	}
	// Mappings added in Settings > Authentication are not a change.
	if _, err := st.CreateGroupMapping(store.GroupMapping{Group: "devs", Role: store.ClusterRoleOperator, Cluster: "dev"}); err != nil {
		t.Fatal(err)
	}
	if out := start(seed); out != "" {
		t.Fatalf("a mapping added in the UI made the start log %q", out)
	}

	out := start(`[{"group":"ops","role":"viewer","cluster":"prod"},{"group":"auditors","role":"viewer","cluster":"prod"}]`)
	for _, want := range []string{
		"WARNING: KUBEBENCH_AUTH_GROUP_MAPPINGS changed after it was seeded on ",
		"the change is ignored; manage the group mappings in Settings > Authentication",
		"2 configured, 3 stored",
		`not stored: {"group":"auditors","role":"viewer","cluster":"prod"}`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log %q lacks %q", out, want)
		}
	}
	if mappings, _ := st.ListGroupMappings(); len(mappings) != 3 {
		t.Fatalf("a changed configuration changed the mappings: %+v", mappings)
	}

	if out := start(""); !strings.Contains(out, "WARNING: KUBEBENCH_AUTH_GROUP_MAPPINGS changed") || !strings.Contains(out, "0 configured, 3 stored") {
		t.Fatalf("removing the configuration logged %q", out)
	}
}
