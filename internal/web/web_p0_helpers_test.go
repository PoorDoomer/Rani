package web

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/PoorDoomer/Rani/internal/domain"
	"github.com/PoorDoomer/Rani/internal/staffauth"
)

func copyTo(w io.Writer, resp *http.Response) (int64, error) {
	return io.Copy(w, resp.Body)
}

type staffFixtureT struct {
	username string
	password string
	secret   string
}

func (s staffFixtureT) totpCode() string {
	c, _ := staffauth.TotpCode(s.secret, time.Now())
	return c
}

func staffFixture(t *testing.T, e *testEnv) staffFixtureT {
	t.Helper()
	pass := "test-password-12345"
	hash, err := staffauth.HashPassword(pass)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := staffauth.GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	u := &domain.StaffUser{Username: "tester", Role: "admin", PasswordHash: hash, TOTPSecret: secret, TOTPEnabled: true}
	if err := e.st.CreateStaff(context.Background(), u); err != nil {
		t.Fatalf("create staff: %v", err)
	}
	return staffFixtureT{username: "tester", password: pass, secret: secret}
}
