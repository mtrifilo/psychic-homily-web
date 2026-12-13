package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"psychic-homily-backend/internal/legal"
	"psychic-homily-backend/internal/stageguard"
)

// registrar registers a new account at address through the sign-up of the API
// at apiOrigin, which also sends the product's verification email to it.
type registrar func(apiOrigin, address string) error

// errAddressTaken is the sign-up's USER_EXISTS answer: an account with the
// address already exists, so this request created nothing.
var errAddressTaken = errors.New("sign-up refused: an account with that address already exists")

// registerTimeout bounds the one sign-up request create makes.
const registerTimeout = 60 * time.Second

// registerClient is the HTTP client of that request. A redirect is answered
// as it is rather than followed, so the sign-up body never goes to any host
// but stage's API, and it keeps no cookies, so the session the sign-up
// answers with is dropped.
func registerClient() *http.Client {
	return &http.Client{
		Timeout:       registerTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// registerDateOfBirth is an adult date of birth, the fixture the first test
// accounts were registered with. Sign-up refuses a request without one.
const registerDateOfBirth = "1990-01-01"

// registerRequest is the body of POST /auth/register
// (handlers/auth.RegisterRequest).
type registerRequest struct {
	Email          string `json:"email"`
	Password       string `json:"password"`
	TermsAccepted  bool   `json:"terms_accepted"`
	TermsVersion   string `json:"terms_version"`
	PrivacyVersion string `json:"privacy_version"`
	DateOfBirth    string `json:"date_of_birth"`
}

// registerAnswer is the part of the sign-up response this command reads. The
// rest carries a session token and the address, and is never decoded.
type registerAnswer struct {
	Success   bool   `json:"success"`
	ErrorCode string `json:"error_code"`
}

// stageRegistrar posts to apiOrigin's sign-up with client. The origin is
// checked on every call (stageguard.CheckAPIOrigin), so no caller can point
// it at production. The accepted legal versions are this checkout's, which
// must match the commit stage runs, as for a minted link. The password is
// random, used once, and never kept: the account signs in only by link. The
// response's session cookie and token are discarded unread.
func stageRegistrar(client *http.Client) registrar {
	return func(apiOrigin, address string) error {
		if err := stageguard.CheckAPIOrigin(apiOrigin); err != nil {
			return err
		}
		password, err := throwawayPassword()
		if err != nil {
			return err
		}
		body, err := json.Marshal(registerRequest{
			Email:          address,
			Password:       password,
			TermsAccepted:  true,
			TermsVersion:   legal.CurrentTermsVersion,
			PrivacyVersion: legal.CurrentPrivacyVersion,
			DateOfBirth:    registerDateOfBirth,
		})
		if err != nil {
			return errors.New("encode the sign-up request")
		}
		req, err := http.NewRequest(http.MethodPost, apiOrigin+"/auth/register", bytes.NewReader(body))
		if err != nil {
			return errors.New("build the sign-up request")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("sign-up request to %s failed: %w", apiOrigin, err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("sign-up on %s answered HTTP %d", apiOrigin, resp.StatusCode)
		}
		var answer registerAnswer
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer); err != nil {
			return fmt.Errorf("sign-up on %s answered a body that is not JSON", apiOrigin)
		}
		if !answer.Success {
			if answer.ErrorCode == "USER_EXISTS" {
				return errAddressTaken
			}
			return fmt.Errorf("refusing: sign-up on %s was refused with error_code=%q", apiOrigin, answer.ErrorCode)
		}
		return nil
	}
}

// throwawayPassword is 32 random bytes, base64url: 43 characters, well inside
// the product's password rules.
func throwawayPassword() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate a password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
