package sieve

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestListScripts_NameAndActiveFlag proves ListScripts maps every server
// script into a ScriptSummary carrying its name and active flag, without
// fetching content.
func TestListScripts_NameAndActiveFlag(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{
		"my-filters": "require [\"fileinto\"];",
		"draft":      "# empty",
	}, "my-filters"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	got, err := client.ListScripts(ctx, testSieveConfig(srv.Addr()))
	if err != nil {
		t.Fatalf("ListScripts() error = %v, want nil", err)
	}

	byName := make(map[string]bool, len(got))
	for _, s := range got {
		byName[s.Name] = s.Active
	}

	if len(byName) != 2 {
		t.Fatalf("ListScripts() = %+v, want 2 entries", got)
	}
	if active, ok := byName["my-filters"]; !ok || !active {
		t.Errorf("ListScripts()[my-filters] active = %v, ok = %v, want true, true", active, ok)
	}
	if active, ok := byName["draft"]; !ok || active {
		t.Errorf("ListScripts()[draft] active = %v, ok = %v, want false, true", active, ok)
	}
}

// TestGetScript_FullContent proves GetScript fetches the full script body
// and the correct active flag.
func TestGetScript_FullContent(t *testing.T) {
	const content = "require [\"fileinto\"];\nif true { fileinto \"Junk\"; }\n"
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{
		"my-filters": content,
	}, "my-filters"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	got, err := client.GetScript(ctx, testSieveConfig(srv.Addr()), "my-filters")
	if err != nil {
		t.Fatalf("GetScript() error = %v, want nil", err)
	}

	if got.Name != "my-filters" {
		t.Errorf("GetScript().Name = %q, want %q", got.Name, "my-filters")
	}
	if got.Content != content {
		t.Errorf("GetScript().Content = %q, want %q", got.Content, content)
	}
	if !got.Active {
		t.Errorf("GetScript().Active = false, want true")
	}
}

// TestGetScript_NotFound proves GetScript surfaces a ScriptRejected for an
// unknown script name (the server's NO "no such script" response), which
// the REST handler layer (G020) further maps to 404 not_found.
func TestGetScript_NotFound(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	_, err := client.GetScript(ctx, testSieveConfig(srv.Addr()), "no-such-script")
	if err == nil {
		t.Fatalf("GetScript() error = nil, want an error for an unknown script")
	}

	var rejected *ScriptRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("GetScript() error = %v, want errors.As match for *ScriptRejected", err)
	}
}

// TestPutScript_Accept proves PutScript uploads content the server then
// reflects back via GetScript.
func TestPutScript_Accept(t *testing.T) {
	srv := newFakeSieveServer(t)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	cfg := testSieveConfig(srv.Addr())

	const content = "require [\"fileinto\"];\nif true { fileinto \"Junk\"; }\n"
	if err := client.PutScript(ctx, cfg, "my-filters", content); err != nil {
		t.Fatalf("PutScript() error = %v, want nil", err)
	}

	got, err := client.GetScript(ctx, cfg, "my-filters")
	if err != nil {
		t.Fatalf("GetScript() after PutScript() error = %v, want nil", err)
	}
	if got.Content != content {
		t.Errorf("GetScript().Content = %q, want %q", got.Content, content)
	}
}

// TestPutScript_Rejected proves a server-side PUTSCRIPT rejection (bad
// syntax/quota/name conflict) surfaces as ScriptRejected, carrying the
// server's own reason text verbatim.
func TestPutScript_Rejected(t *testing.T) {
	srv := newFakeSieveServer(t, withPutRejection("bad-script", "line 3: syntax error"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	err := client.PutScript(ctx, testSieveConfig(srv.Addr()), "bad-script", "garbage")
	if err == nil {
		t.Fatalf("PutScript() error = nil, want an error")
	}

	var rejected *ScriptRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("PutScript() error = %v, want errors.As match for *ScriptRejected", err)
	}
	if rejected.Reason != "line 3: syntax error" {
		t.Errorf("ScriptRejected.Reason = %q, want %q", rejected.Reason, "line 3: syntax error")
	}
}

// TestDeleteScript_Accept proves DeleteScript removes an inactive script.
func TestDeleteScript_Accept(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{
		"draft": "# empty",
	}, ""))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	cfg := testSieveConfig(srv.Addr())

	if err := client.DeleteScript(ctx, cfg, "draft"); err != nil {
		t.Fatalf("DeleteScript() error = %v, want nil", err)
	}

	list, err := client.ListScripts(ctx, cfg)
	if err != nil {
		t.Fatalf("ListScripts() after DeleteScript() error = %v, want nil", err)
	}
	if len(list) != 0 {
		t.Fatalf("ListScripts() after DeleteScript() = %+v, want empty", list)
	}
}

// TestDeleteScript_RejectedActiveScript proves deleting the currently-active
// script surfaces as ScriptRejected (RFC 5804 §2.10), not a generic error.
func TestDeleteScript_RejectedActiveScript(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{
		"my-filters": "require [\"fileinto\"];",
	}, "my-filters"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	err := client.DeleteScript(ctx, testSieveConfig(srv.Addr()), "my-filters")
	if err == nil {
		t.Fatalf("DeleteScript() error = nil, want an error for the active script")
	}

	var rejected *ScriptRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("DeleteScript() error = %v, want errors.As match for *ScriptRejected", err)
	}
}

// TestDeleteScript_ServerRejection proves a server-injected DELETESCRIPT
// rejection surfaces as ScriptRejected with the server's reason text.
func TestDeleteScript_ServerRejection(t *testing.T) {
	srv := newFakeSieveServer(t,
		withSieveScripts(map[string]string{"draft": "# empty"}, ""),
		withDeleteRejection("draft", "quota exceeded"),
	)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	err := client.DeleteScript(ctx, testSieveConfig(srv.Addr()), "draft")
	if err == nil {
		t.Fatalf("DeleteScript() error = nil, want an error")
	}

	var rejected *ScriptRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("DeleteScript() error = %v, want errors.As match for *ScriptRejected", err)
	}
	if rejected.Reason != "quota exceeded" {
		t.Errorf("ScriptRejected.Reason = %q, want %q", rejected.Reason, "quota exceeded")
	}
}

// TestSetActive_Accept proves SetActive marks the named script active and
// clears the previous active script.
func TestSetActive_Accept(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{
		"my-filters": "require [\"fileinto\"];",
		"draft":      "# empty",
	}, "my-filters"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	cfg := testSieveConfig(srv.Addr())

	if err := client.SetActive(ctx, cfg, "draft"); err != nil {
		t.Fatalf("SetActive() error = %v, want nil", err)
	}

	list, err := client.ListScripts(ctx, cfg)
	if err != nil {
		t.Fatalf("ListScripts() after SetActive() error = %v, want nil", err)
	}
	for _, s := range list {
		if s.Name == "draft" && !s.Active {
			t.Errorf("ListScripts() draft.Active = false, want true after SetActive")
		}
		if s.Name == "my-filters" && s.Active {
			t.Errorf("ListScripts() my-filters.Active = true, want false after SetActive(draft)")
		}
	}
}

// TestSetActive_DeactivateAll proves SetActive with an empty name issues
// SETACTIVE "" (RFC 5804 §2.9), deactivating Sieve processing entirely
// without deleting any script.
func TestSetActive_DeactivateAll(t *testing.T) {
	srv := newFakeSieveServer(t, withSieveScripts(map[string]string{
		"my-filters": "require [\"fileinto\"];",
	}, "my-filters"))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	cfg := testSieveConfig(srv.Addr())

	if err := client.SetActive(ctx, cfg, ""); err != nil {
		t.Fatalf("SetActive(\"\") error = %v, want nil", err)
	}

	list, err := client.ListScripts(ctx, cfg)
	if err != nil {
		t.Fatalf("ListScripts() after SetActive(\"\") error = %v, want nil", err)
	}
	for _, s := range list {
		if s.Active {
			t.Errorf("ListScripts() = %+v, want no active script after SetActive(\"\")", list)
		}
		if s.Name != "my-filters" {
			t.Errorf("ListScripts() = %+v, want my-filters still present (not deleted)", list)
		}
	}
	if len(list) != 1 {
		t.Fatalf("ListScripts() = %+v, want my-filters still present, not deleted", list)
	}
}

// TestSetActive_Rejected proves a server-injected SETACTIVE rejection
// surfaces as ScriptRejected.
func TestSetActive_Rejected(t *testing.T) {
	srv := newFakeSieveServer(t,
		withSieveScripts(map[string]string{"my-filters": "require [\"fileinto\"];"}, ""),
		withSetActiveRejection("my-filters", "cannot activate: internal error"),
	)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := &Client{}
	err := client.SetActive(ctx, testSieveConfig(srv.Addr()), "my-filters")
	if err == nil {
		t.Fatalf("SetActive() error = nil, want an error")
	}

	var rejected *ScriptRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("SetActive() error = %v, want errors.As match for *ScriptRejected", err)
	}
}
