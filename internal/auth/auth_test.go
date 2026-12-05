package auth

import (
	"testing"
	"time"
)

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse battery") {
		t.Fatal("correct password rejected")
	}
	if CheckPassword(h, "wrong") || CheckPassword("garbage", "x") || CheckPasswordOrDummy("", "x") {
		t.Fatal("wrong password accepted")
	}
}

func TestValidatePassword(t *testing.T) {
	if ValidatePassword("short") == nil {
		t.Fatal("short password accepted")
	}
	if ValidatePassword(RandomPassword()) != nil {
		t.Fatal("generated password should be valid")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(2, time.Minute)
	now := time.Now()
	l.nowFunc = func() time.Time { return now }
	l.Fail("u")
	l.Fail("u")
	if l.Allowed("u") {
		t.Fatal("should be locked after 2 failures")
	}
	if !l.Allowed("other") {
		t.Fatal("other keys unaffected")
	}
	now = now.Add(2 * time.Minute)
	if !l.Allowed("u") {
		t.Fatal("should unlock after window")
	}
}
