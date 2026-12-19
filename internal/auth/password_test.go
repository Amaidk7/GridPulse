package auth

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestPasswordHashAndCheck(t *testing.T) {
	h, err := HashPassword("correct-horse-battery", bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h, "correct-horse") {
		t.Fatal("hash must not contain the password")
	}
	if !CheckPassword(h, "correct-horse-battery") {
		t.Fatal("right password must verify")
	}
	if CheckPassword(h, "correct-horse-batterY") || CheckPassword(h, "") {
		t.Fatal("wrong password must not verify")
	}
}

func TestPasswordPolicy(t *testing.T) {
	if _, err := HashPassword("short", bcrypt.MinCost); err == nil {
		t.Fatal("short password must be rejected")
	}
	if _, err := HashPassword(strings.Repeat("a", 73), bcrypt.MinCost); err == nil {
		t.Fatal("over 72 bytes must be rejected (bcrypt ignores the rest)")
	}
	if _, err := HashPassword(strings.Repeat("a", 72), bcrypt.MinCost); err != nil {
		t.Fatalf("72 bytes is fine: %v", err)
	}
}
