package agentapi

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestIdentityRoundTrip(t *testing.T) {
	for _, id := range []Identity{
		{Cloud: CloudAWS, Document: `{"instanceId":"i-1234567890abcdef0"}`, Signature: "c2ln"},
		{Cloud: CloudGCP, Token: "eyJhbGciOiJSUzI1NiJ9.e30.c2ln"},
		{Cloud: CloudAzure, Signature: "MIIEEgYJ"},
	} {
		s, err := EncodeIdentity(id)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(s, "=+/") {
			t.Fatalf("not raw base64url: %q", s)
		}
		got, err := DecodeIdentity(s)
		if err != nil || got != id {
			t.Fatalf("round trip %+v -> %+v (%v)", id, got, err)
		}
	}
}

func TestIdentityRejects(t *testing.T) {
	enc := func(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	cases := map[string]string{
		"empty":            "",
		"padded":           base64.URLEncoding.EncodeToString([]byte(`{"cloud":"gcp","token":"tt"}`)),
		"std alphabet":     strings.ReplaceAll(enc(`{"cloud":"gcp","token":"t>>?"}`), "-", "+"),
		"not json":         enc("nope"),
		"unknown field":    enc(`{"cloud":"gcp","token":"t","extra":1}`),
		"trailing":         enc(`{"cloud":"gcp","token":"t"}{}`),
		"unknown cloud":    enc(`{"cloud":"oracle","token":"t"}`),
		"aws no signature": enc(`{"cloud":"aws","document":"d"}`),
		"aws with token":   enc(`{"cloud":"aws","document":"d","signature":"s","token":"t"}`),
		"gcp no token":     enc(`{"cloud":"gcp"}`),
		"azure no sig":     enc(`{"cloud":"azure"}`),
		"too large":        strings.Repeat("A", MaxIdentityHeader+1),
	}
	for name, s := range cases {
		if _, err := DecodeIdentity(s); !errors.Is(err, ErrInvalidIdentity) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := EncodeIdentity(Identity{Cloud: CloudAWS, Document: "d"}); !errors.Is(err, ErrInvalidIdentity) {
		t.Errorf("encode invalid: %v", err)
	}
	if _, err := EncodeIdentity(Identity{Cloud: CloudGCP, Token: strings.Repeat("x", MaxIdentityHeader)}); !errors.Is(err, ErrInvalidIdentity) {
		t.Errorf("encode oversized: %v", err)
	}
}
