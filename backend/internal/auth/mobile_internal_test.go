package auth

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

const (
	mobileInternalTestKey       = "cfdccf3f4c9aab322188e983a6f25a9ecc26c4c7b44aeba2b8d4aa872e4ff193"
	mobileInternalTestSignature = "UfCzDZnOEsatA9M_TkU1NJAORGjxGYqZ34JhJYVg9Gc"
)

func TestMobileInternalSignatureMatchesNode(t *testing.T) {
	t.Parallel()
	authenticator, err := New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	key, err := deriveKey(testSecret, "mobile-internal")
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(key); got != mobileInternalTestKey {
		t.Errorf("mobile internal key = %s", got)
	}
	request := mobileInternalTestRequest()
	signature, err := authenticator.SignMobileInternalRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	if signature != mobileInternalTestSignature {
		t.Errorf("signature = %q, want %q", signature, mobileInternalTestSignature)
	}
	if err := authenticator.VerifyMobileInternalRequest(request, signature, time.Unix(1790510400, 0)); err != nil {
		t.Errorf("Node signature rejected: %v", err)
	}
	request.Path = MobileDocumentPath
	if err := authenticator.VerifyMobileInternalRequest(request, signature, time.Unix(1790510400, 0)); err == nil {
		t.Fatal("a regeneration signature authorized a document change")
	}
	if _, err := authenticator.SignMobileInternalRequest(request); err != nil {
		t.Fatalf("sign document request: %v", err)
	}
}

func TestMobileInternalRequestRejectsAlterations(t *testing.T) {
	t.Parallel()
	authenticator, err := New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	original := mobileInternalTestRequest()
	signature, err := authenticator.SignMobileInternalRequest(original)
	if err != nil {
		t.Fatal(err)
	}
	differentNonce, err := NewMobileInternalNonce()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		change func(*MobileInternalRequest)
	}{
		{name: "method", change: func(request *MobileInternalRequest) { request.Method = "PUT" }},
		{name: "path", change: func(request *MobileInternalRequest) { request.Path = "/api/internal/mobile/v1/other" }},
		{name: "body", change: func(request *MobileInternalRequest) { request.Body = []byte(`{"operation":"start"}`) }},
		{name: "credential", change: func(request *MobileInternalRequest) {
			request.Authorization = "Bearer dossier_pat_" + strings.Repeat("b", 43)
		}},
		{name: "nonce", change: func(request *MobileInternalRequest) { request.Nonce = differentNonce }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := original
			test.change(&request)
			if err := authenticator.VerifyMobileInternalRequest(request, signature, time.Unix(1790510400, 0)); !errors.Is(err, ErrMobileInternalAuth) {
				t.Errorf("altered request error = %v", err)
			}
		})
	}
	other, err := New(strings.Repeat("b", 32), testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.VerifyMobileInternalRequest(original, signature, time.Unix(1790510400, 0)); !errors.Is(err, ErrMobileInternalAuth) {
		t.Errorf("wrong key error = %v", err)
	}
}

func TestMobileInternalRequestValidatesShapesAndFreshness(t *testing.T) {
	t.Parallel()
	authenticator, err := New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	expired := mobileInternalTestRequest()
	expired.Timestamp -= 31
	signature, err := authenticator.SignMobileInternalRequest(expired)
	if err != nil {
		t.Fatal(err)
	}
	if err := authenticator.VerifyMobileInternalRequest(expired, signature, time.Unix(1790510400, 0)); !errors.Is(err, ErrMobileInternalAuth) {
		t.Errorf("expired request error = %v", err)
	}
	invalidNonce := mobileInternalTestRequest()
	invalidNonce.Nonce = "short"
	if _, err := authenticator.SignMobileInternalRequest(invalidNonce); !errors.Is(err, ErrMobileInternalAuth) {
		t.Errorf("invalid nonce error = %v", err)
	}
	oversized := mobileInternalTestRequest()
	oversized.Body = make([]byte, maxMobileInternalBody+1)
	if _, err := authenticator.SignMobileInternalRequest(oversized); !errors.Is(err, ErrMobileInternalAuth) {
		t.Errorf("oversized body error = %v", err)
	}
	if err := authenticator.VerifyMobileInternalRequest(mobileInternalTestRequest(), "abc", time.Unix(1790510400, 0)); !errors.Is(err, ErrMobileInternalAuth) {
		t.Errorf("invalid signature error = %v", err)
	}
}

func TestNewMobileInternalNonce(t *testing.T) {
	t.Parallel()
	first, err := NewMobileInternalNonce()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewMobileInternalNonce()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) != 24 {
		t.Errorf("nonces = %q, %q", first, second)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil || len(decoded) != 18 {
		t.Errorf("nonce decoding = %d bytes, %v", len(decoded), err)
	}
}

func mobileInternalTestRequest() MobileInternalRequest {
	return MobileInternalRequest{
		Method:        "POST",
		Path:          MobileInternalPath,
		Timestamp:     1790510400,
		Nonce:         "AAECAwQFBgcICQoLDA0ODxAR",
		Authorization: "Bearer dossier_pat_" + strings.Repeat("a", 43),
		Body:          []byte(`{"operation":"status"}`),
	}
}
