package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestNormalizeName(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		def      string
		wantName string
		wantPass string
	}{
		{"empty uses default", "", "Charmol", "Charmol", ""},
		{"whitespace uses default", "   \t\n ", "شرمول", "شرمول", ""},
		{"empty default falls back", "  ", "", "Charmol", ""},
		{"plain pseudo trimmed", "  hassan_84  ", "Charmol", "hassan_84", ""},
		{"classic tripcode", "Alice#secret", "Charmol", "Alice", "secret"},
		{"secure tripcode", "Alice##secret", "Charmol", "Alice", "#secret"},
		{"secure with hash in secret", "Alice###x", "Charmol", "Alice", "##x"},
		{"empty secret is no tripcode", "Alice#", "Charmol", "Alice", ""},
		{"empty secure secret is no tripcode", "Alice##", "Charmol", "Alice", ""},
		{"empty name before hash uses default", "#secret", "Charmol", "Charmol", "secret"},
		{"empty secure name uses default", "  ##secret", "شرمول", "شرمول", "#secret"},
		{"control chars stripped", "Al\x00i\x07ce\x1b", "Charmol", "Alice", ""},
		{"control chars in name with trip", "Bo\x00b#pw", "Charmol", "Bob", "pw"},
		{"too long name capped", strings.Repeat("a", 60), "Charmol", strings.Repeat("a", 40), ""},
		{"long name keeps tripcode", strings.Repeat("ب", 50) + "#pw", "Charmol", strings.Repeat("ب", 40), "pw"},
		{"spaces trimmed after split", "  Bob  # secret ", "Charmol", "Bob", "secret"},
		{"inner spaces kept in secret", "Bob#a b", "Charmol", "Bob", "a b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			name, pass := NormalizeName(tc.raw, tc.def)
			if name != tc.wantName {
				t.Fatalf("name = %q, want %q", name, tc.wantName)
			}
			if pass != tc.wantPass {
				t.Fatalf("password = %q, want %q", pass, tc.wantPass)
			}
			if utf8.RuneCountInString(name) > MaxNameRunes {
				t.Fatalf("name exceeds %d runes: %q", MaxNameRunes, name)
			}
		})
	}
}

func TestParseTripcodeInput(t *testing.T) {
	in := ParseTripcodeInput("  Name##sec  ", "Charmol")
	if in.Name != "Name" || in.Secret != "sec" || in.Mode != TripSecure || !in.HasTripcode() {
		t.Fatalf("unexpected input: %+v", in)
	}
	in = ParseTripcodeInput("Name#sec", "Charmol")
	if in.Name != "Name" || in.Secret != "sec" || in.Mode != TripClassic {
		t.Fatalf("unexpected input: %+v", in)
	}
	in = ParseTripcodeInput("Name", "Charmol")
	if in.Name != "Name" || in.Mode != TripNone || in.HasTripcode() {
		t.Fatalf("unexpected input: %+v", in)
	}
}

func TestTripcodeClassicDeterministicAndFormat(t *testing.T) {
	r := &Resolver{SecureSecret: []byte("server-key")}
	got1 := r.TripcodeClassic("secret")
	got2 := r.TripcodeClassic("secret")
	if got1 != got2 {
		t.Fatalf("classic tripcode not deterministic: %q vs %q", got1, got2)
	}
	sum := sha256.Sum256([]byte("secret"))
	want := "!" + base64.RawURLEncoding.EncodeToString(sum[:9])
	if got1 != want {
		t.Fatalf("classic tripcode = %q, want %q", got1, want)
	}
	if !strings.HasPrefix(got1, "!") || strings.HasPrefix(got1, "!!") {
		t.Fatalf("classic tripcode must have single ! prefix: %q", got1)
	}
	if strings.ContainsAny(got1, "+/=") {
		t.Fatalf("classic tripcode is not unpadded base64url: %q", got1)
	}
	if n := len(got1) - 1; n < 10 || n > 12 {
		t.Fatalf("classic tripcode body length = %d, want 10..12", n)
	}
	if r.TripcodeClassic("other") == got1 {
		t.Fatal("different secrets produced the same classic tripcode")
	}
	// Classic tripcodes must not depend on server secrets.
	r2 := &Resolver{SecureSecret: []byte("another-key")}
	if r2.TripcodeClassic("secret") != got1 {
		t.Fatal("classic tripcode changed with SecureSecret")
	}
	if r.TripcodeClassic("") != "" {
		t.Fatal("empty secret should yield empty classic tripcode")
	}
}

func TestTripcodeSecure(t *testing.T) {
	r := &Resolver{SecureSecret: []byte("server-key")}
	got1 := r.TripcodeSecure("secret")
	got2 := r.TripcodeSecure("secret")
	if got1 != got2 {
		t.Fatalf("secure tripcode not deterministic: %q vs %q", got1, got2)
	}
	mac := hmac.New(sha256.New, []byte("server-key"))
	mac.Write([]byte("secret"))
	want := "!!" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:10])
	if got1 != want {
		t.Fatalf("secure tripcode = %q, want %q", got1, want)
	}
	if !strings.HasPrefix(got1, "!!") || strings.ContainsAny(got1, "+/=") {
		t.Fatalf("bad secure tripcode format: %q", got1)
	}
	if r.TripcodeSecure("secret") == r.TripcodeSecure("secret2") {
		t.Fatal("different secrets produced same secure tripcode")
	}
	r2 := &Resolver{SecureSecret: []byte("other-server-key")}
	if r2.TripcodeSecure("secret") == got1 {
		t.Fatal("secure tripcode must differ when SecureSecret differs")
	}
	if r.TripcodeSecure("") != "" {
		t.Fatal("empty secret should yield empty secure tripcode")
	}
}

func TestResolverParseName(t *testing.T) {
	r := &Resolver{SecureSecret: []byte("k")}

	name, classic, secure := r.ParseName("  Alice#pw  ", "Charmol")
	if name != "Alice" || classic != r.TripcodeClassic("pw") || secure != "" {
		t.Fatalf("classic parse = (%q, %q, %q)", name, classic, secure)
	}

	name, classic, secure = r.ParseName("Alice##pw", "Charmol")
	if name != "Alice" || classic != "" || secure != "pw" {
		t.Fatalf("secure parse = (%q, %q, %q)", name, classic, secure)
	}

	name, classic, secure = r.ParseName("", "Charmol")
	if name != "Charmol" || classic != "" || secure != "" {
		t.Fatalf("anon parse = (%q, %q, %q)", name, classic, secure)
	}
}

func TestThreadPosterID(t *testing.T) {
	board := []byte("board-secret")
	ipToken, _ := hex.DecodeString("00112233445566778899aabbccddeeff")

	got := ThreadPosterID(board, 42, ipToken)
	if len(got) != 8 {
		t.Fatalf("poster ID length = %d (%q), want 8", len(got), got)
	}
	if strings.ContainsAny(got, "+/=") {
		t.Fatalf("poster ID is not unpadded base64url: %q", got)
	}
	// Stability.
	if ThreadPosterID(board, 42, ipToken) != got {
		t.Fatal("poster ID is not stable")
	}
	// Manual derivation.
	mac := hmac.New(sha256.New, board)
	mac.Write([]byte("42|" + hex.EncodeToString(ipToken)))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:6])
	if got != want {
		t.Fatalf("poster ID = %q, want %q", got, want)
	}
	// Scoping.
	if ThreadPosterID(board, 43, ipToken) == got {
		t.Fatal("poster ID must differ across threads")
	}
	otherIP, _ := hex.DecodeString("ffeeddccbbaa99887766554433221100")
	if ThreadPosterID(board, 42, otherIP) == got {
		t.Fatal("poster ID must differ across IP tokens")
	}
	if ThreadPosterID([]byte("other-board"), 42, ipToken) == got {
		t.Fatal("poster ID must differ across board secrets")
	}
}

func TestDeleteTokens(t *testing.T) {
	tok1 := NewDeleteToken()
	tok2 := NewDeleteToken()
	if tok1 == "" || tok1 == tok2 {
		t.Fatalf("delete tokens should be unique and non-empty: %q %q", tok1, tok2)
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok1)
	if err != nil || len(raw) != 32 {
		t.Fatalf("delete token should decode to 32 bytes: len=%d err=%v", len(raw), err)
	}
	if strings.ContainsAny(tok1, "+/=") {
		t.Fatalf("delete token is not unpadded base64url: %q", tok1)
	}

	hash := HashDeleteToken(tok1)
	if len(hash) != sha256.Size {
		t.Fatalf("hash length = %d, want %d", len(hash), sha256.Size)
	}
	want := sha256.Sum256([]byte(tok1))
	if string(hash) != string(want[:]) {
		t.Fatal("HashDeleteToken is not SHA-256(token)")
	}
	if !VerifyDeleteToken(tok1, hash) {
		t.Fatal("valid token did not verify")
	}
	if VerifyDeleteToken(tok2, hash) {
		t.Fatal("wrong token verified")
	}
	if VerifyDeleteToken("", hash) {
		t.Fatal("empty token verified")
	}
	if VerifyDeleteToken(tok1, nil) || VerifyDeleteToken(tok1, hash[:16]) {
		t.Fatal("malformed hash verified")
	}
	if VerifyDeleteToken(tok1, HashDeleteToken(tok2)) {
		t.Fatal("token verified against another token's hash")
	}
}

func TestRotatingSecret(t *testing.T) {
	rs, err := NewRotatingSecret()
	if err != nil {
		t.Fatalf("NewRotatingSecret: %v", err)
	}
	s1 := rs.Current()
	if len(s1) != 32 {
		t.Fatalf("secret length = %d, want 32", len(s1))
	}
	// Returned slice must be a copy.
	s1[0] ^= 0xff
	if string(rs.Current()) == string(s1) {
		t.Fatal("Current returned internal slice")
	}

	before := rs.Current()
	if err := rs.Rotate(); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	after := rs.Current()
	if len(after) != 32 || string(before) == string(after) {
		t.Fatalf("secret did not rotate: before=%x after=%x", before, after)
	}
	// Concurrent access should be race-free under -race and never expose nil.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = rs.Current()
				if j%10 == 0 {
					_ = rs.Rotate()
				}
			}
		}()
	}
	wg.Wait()
	if len(rs.Current()) != 32 {
		t.Fatal("secret corrupted after concurrent rotation")
	}
}
