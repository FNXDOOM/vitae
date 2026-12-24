package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	// Each signed request is bound to one exact internal RPC.
	MobileInternalPath    = "/api/internal/mobile/v1/unit-regeneration"
	MobileDocumentPath    = "/api/internal/mobile/v1/document-change"
	MobileAIPath          = "/api/internal/mobile/v1/document-ai"
	MobileReadPath        = "/api/internal/mobile/v1/application-read"
	MobileDraftPath       = "/api/internal/mobile/v1/reply-draft"
	MobileReplyPath       = "/api/internal/mobile/v1/reply"
	MobileInterviewPath   = "/api/internal/mobile/v1/interview"
	MobileReviewPath      = "/api/internal/mobile/v1/agent-review"
	MobileSearchPath      = "/api/internal/mobile/v1/position-search"
	maxMobileInternalBody = 64 * 1024
	maxMobileInternalSkew = 30
)

// ErrMobileInternalAuth is returned without details that could aid replay or enumeration.
var ErrMobileInternalAuth = errors.New("invalid mobile internal authentication")

// MobileInternalRequest is the exact canonical request covered by the signature.
type MobileInternalRequest struct {
	Method        string
	Path          string
	Timestamp     int64
	Nonce         string
	Authorization string
	Body          []byte
}

// NewMobileInternalNonce returns 144 random bits in base64url form.
func NewMobileInternalNonce() (string, error) {
	value := make([]byte, 18)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

// SignMobileInternalRequest signs the exact method, path, time, nonce, body, and credential.
func (a *Authenticator) SignMobileInternalRequest(request MobileInternalRequest) (string, error) {
	if err := validateMobileInternalRequest(request); err != nil {
		return "", err
	}
	return a.mobileInternalSignature(request), nil
}

// VerifyMobileInternalRequest verifies signature shape, freshness, and HMAC in constant time.
func (a *Authenticator) VerifyMobileInternalRequest(
	request MobileInternalRequest,
	signature string,
	now time.Time,
) error {
	if err := validateMobileInternalRequest(request); err != nil {
		return err
	}
	skew := now.Unix() - request.Timestamp
	if skew < 0 {
		skew = -skew
	}
	if skew > maxMobileInternalSkew {
		return ErrMobileInternalAuth
	}
	if len(signature) != 43 {
		return ErrMobileInternalAuth
	}
	actual, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || len(actual) != sha256.Size {
		return ErrMobileInternalAuth
	}
	expected, err := base64.RawURLEncoding.DecodeString(a.mobileInternalSignature(request))
	if err != nil || !hmac.Equal(actual, expected) {
		return ErrMobileInternalAuth
	}
	return nil
}

func validateMobileInternalRequest(request MobileInternalRequest) error {
	if request.Method != "POST" || (request.Path != MobileInternalPath && request.Path != MobileDocumentPath && request.Path != MobileAIPath && request.Path != MobileReadPath && request.Path != MobileDraftPath && request.Path != MobileReplyPath && request.Path != MobileInterviewPath && request.Path != MobileReviewPath && request.Path != MobileSearchPath) {
		return ErrMobileInternalAuth
	}
	if request.Timestamp <= 0 {
		return ErrMobileInternalAuth
	}
	if len(request.Nonce) != 24 {
		return ErrMobileInternalAuth
	}
	nonce, err := base64.RawURLEncoding.DecodeString(request.Nonce)
	if err != nil || len(nonce) != 18 {
		return ErrMobileInternalAuth
	}
	if len(request.Authorization) == 0 || len(request.Authorization) > 4096 {
		return ErrMobileInternalAuth
	}
	if len(request.Body) > maxMobileInternalBody {
		return ErrMobileInternalAuth
	}
	return nil
}

func (a *Authenticator) mobileInternalSignature(request MobileInternalRequest) string {
	mac := hmac.New(sha256.New, a.mobileInternalKey)
	_, _ = mac.Write([]byte(mobileInternalCanonicalRequest(request)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func mobileInternalCanonicalRequest(request MobileInternalRequest) string {
	return strings.Join([]string{
		"dossier-mobile-internal-v1",
		"dossier-go",
		"dossier-next",
		request.Method,
		request.Path,
		strconv.FormatInt(request.Timestamp, 10),
		request.Nonce,
		mobileInternalHash(request.Body),
		mobileInternalHash([]byte(request.Authorization)),
	}, "\n")
}

func mobileInternalHash(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}
