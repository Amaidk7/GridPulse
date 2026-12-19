package auth

import (
	"errors"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	// BcryptCost: ~250ms per hash. Chhota karne ka matlab brute force aasan.
	BcryptCost        = 12
	MinPasswordLength = 10
	maxPasswordBytes  = 72 // bcrypt sirf pehle 72 bytes dekhta hai
)

var ErrWeakPassword = errors.New("password must be 10 to 72 characters")

func ValidatePassword(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength || len(pw) > maxPasswordBytes {
		return ErrWeakPassword
	}
	return nil
}

func HashPassword(pw string, cost int) (string, error) {
	if err := ValidatePassword(pw); err != nil {
		return "", err
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), cost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

var (
	dummyOnce sync.Once
	dummyHash []byte
)

// DummyCheck: user maujood nahi hai tab bhi utna hi time lagao jitna asli check mein lagta.
// Isse "ye email registered hai ya nahi" timing se pata nahi chalta.
func DummyCheck(pw string) {
	dummyOnce.Do(func() {
		dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy-password-for-timing"), BcryptCost)
	})
	_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(pw))
}
