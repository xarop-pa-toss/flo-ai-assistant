package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
)

const secretPlaintext = "calendar-secret-token-value"

func newCredentialStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "credentials.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := store.New(db)
	if err := repo.CreateUser(context.Background(), store.User{
		ID: "u_owner", DisplayName: "Owner", Role: auth.RoleOwner, PINHash: "unused",
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return repo
}

func TestResolverReturnsPlaintextOnlyToCaller(t *testing.T) {
	repo := newCredentialStore(t)
	key := bytes.Repeat([]byte{0x42}, auth.DataKeyLength)
	blob, err := auth.Encrypt(key, []byte(secretPlaintext))
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := repo.SetCredential(context.Background(), "u_owner", "calendar", blob); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	resolver := tools.NewResolver(repo, key)
	got, err := resolver.Resolve(context.Background(), "u_owner", "calendar")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got != secretPlaintext {
		t.Fatalf("resolved value = %q, want the stored plaintext", got)
	}
}

func TestResolverMissingAndWrongKeyErrorsAreGeneric(t *testing.T) {
	repo := newCredentialStore(t)
	ctx := context.Background()
	key := bytes.Repeat([]byte{0x42}, auth.DataKeyLength)

	resolver := tools.NewResolver(repo, key)
	if _, err := resolver.Resolve(ctx, "u_owner", "calendar"); !errors.Is(err, tools.ErrCredentialMissing) {
		t.Fatalf("missing credential err = %v, want ErrCredentialMissing", err)
	}

	blob, err := auth.Encrypt(key, []byte(secretPlaintext))
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := repo.SetCredential(ctx, "u_owner", "calendar", blob); err != nil {
		t.Fatalf("set credential: %v", err)
	}
	wrongKey := bytes.Repeat([]byte{0x24}, auth.DataKeyLength)
	_, err = tools.NewResolver(repo, wrongKey).Resolve(ctx, "u_owner", "calendar")
	if !errors.Is(err, tools.ErrCredentialUnreadable) {
		t.Fatalf("wrong key err = %v, want ErrCredentialUnreadable", err)
	}
	if strings.Contains(err.Error(), secretPlaintext) {
		t.Fatal("decrypt error leaked the plaintext credential")
	}

	if _, err := tools.NewResolver(repo, nil).Resolve(ctx, "u_owner", "calendar"); !errors.Is(err, tools.ErrCredentialMissing) {
		t.Fatalf("no-key err = %v, want ErrCredentialMissing", err)
	}
}

type credentialProbe struct {
	Resolver *tools.Resolver
}

func (credentialProbe) Name() string { return "test.credential_probe" }

func (p credentialProbe) Run(ctx context.Context, _ struct{}, _ auth.AuthSession) (tools.ToolResult, error) {
	if _, err := p.Resolver.Resolve(ctx, "u_owner", "calendar"); err != nil {
		return tools.ToolResult{
			Spoken: "I couldn't load that credential.",
			Detail: json.RawMessage(`{"provider":"calendar"}`),
			Error:  &tools.ToolError{Code: "credential_missing", Message: "credential missing"},
		}, nil
	}
	return tools.ToolResult{
		Spoken: "The calendar credential is available.",
		Detail: json.RawMessage(`{"provider":"calendar","present":true}`),
	}, nil
}

func TestCredentialPlaintextNeverEntersResultOrLogs(t *testing.T) {
	repo := newCredentialStore(t)
	ctx := context.Background()
	key := bytes.Repeat([]byte{0x42}, auth.DataKeyLength)
	blob, err := auth.Encrypt(key, []byte(secretPlaintext))
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := repo.SetCredential(ctx, "u_owner", "calendar", blob); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	var logs bytes.Buffer
	original := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(original) })

	r := tools.NewRegistry()
	tools.Register(r, credentialProbe{Resolver: tools.NewResolver(repo, key)}, tools.Spec{
		Name:   "test.credential_probe",
		Schema: map[string]any{"type": "object", "properties": map[string]any{}},
	})
	result, err := r.Invoke(ctx, "test.credential_probe", json.RawMessage(`{}`), ownerActor())
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if strings.Contains(string(encoded), secretPlaintext) || strings.Contains(result.Spoken, secretPlaintext) {
		t.Fatal("credential plaintext appeared in the ToolResult")
	}
	if strings.Contains(logs.String(), secretPlaintext) {
		t.Fatal("credential plaintext appeared in log output")
	}
}
