package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Admin sign-in by mobile OTP. Only numbers saved on an admin account can sign in.
// Until an SMS service is connected the portal runs in "dummy" mode: the code is a fixed
// value held on the server (ADMIN_DUMMY_OTP, or a random one stored once in the database
// and printed in the server log), and nothing is texted.

const (
	otpTTL         = 5 * time.Minute
	otpMaxTries    = 5
	otpResendAfter = 30 * time.Second
)

type otpEntry struct {
	hash    [32]byte
	expires time.Time
	sent    time.Time
	tries   int
}

type otpStore struct {
	mu sync.Mutex
	m  map[string]*otpEntry
}

var otps = &otpStore{m: map[string]*otpEntry{}}

func otpHash(phone, code string) [32]byte { return sha256.Sum256([]byte(phone + ":" + code)) }

func sixDigits() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// dummyOTP returns the fixed test code, creating one on first use.
func (a *App) dummyOTP() string {
	if v := strings.TrimSpace(os.Getenv("ADMIN_DUMMY_OTP")); len(v) >= 4 && allDigits(v) {
		return v
	}
	if v := a.db.getSetting("admin_dummy_otp"); v != "" {
		return v
	}
	v := sixDigits()
	a.db.setSetting("admin_dummy_otp", v)
	return v
}

func (a *App) otpMode() string { return "dummy" } // SMS providers are added here later

func (d *DB) adminByPhone(phone string) (*User, bool) {
	if phone == "" {
		return nil, false
	}
	var u User
	err := d.QueryRow(`SELECT id,username,name,class_name,role FROM users WHERE role='admin' AND phone=?`, phone).Scan(&u.ID, &u.Username, &u.Name, &u.Class, &u.Role)
	return &u, err == nil
}

// otpRequest: always answers the same way, so nobody can learn which numbers are registered.
func (a *App) otpRequest(w http.ResponseWriter, r *http.Request) {
	var in struct{ Phone string }
	if !readJSON(w, r, &in, 512) {
		return
	}
	phone := normPhone(in.Phone)
	if a.tooMany(w, "otp-ip:"+a.clientIP(r)) || a.tooMany(w, "otp-ph:"+phone) {
		return
	}
	if len(phone) != 10 {
		jerr(w, 400, "enter your 10-digit mobile number")
		return
	}
	if _, ok := a.db.adminByPhone(phone); ok {
		otps.mu.Lock()
		if e := otps.m[phone]; e != nil && time.Since(e.sent) < otpResendAfter {
			otps.mu.Unlock()
			jerr(w, 429, "please wait 30 seconds before asking for another code")
			return
		}
		code := a.dummyOTP() // dummy mode: no SMS is sent
		otps.m[phone] = &otpEntry{hash: otpHash(phone, code), expires: time.Now().Add(otpTTL), sent: time.Now()}
		otps.mu.Unlock()
	}
	writeJSON(w, 200, map[string]any{"sent": true, "mode": a.otpMode(), "expires_minutes": int(otpTTL.Minutes())})
}

func (a *App) otpVerify(w http.ResponseWriter, r *http.Request) {
	var in struct{ Phone, Code string }
	if !readJSON(w, r, &in, 512) {
		return
	}
	phone, code := normPhone(in.Phone), strings.TrimSpace(in.Code)
	if a.tooMany(w, "otpv-ip:"+a.clientIP(r)) || a.tooMany(w, "otpv-ph:"+phone) {
		return
	}
	bad := func() { jerr(w, 401, "wrong or expired code") }
	otps.mu.Lock()
	e := otps.m[phone]
	if e == nil || time.Now().After(e.expires) {
		delete(otps.m, phone)
		otps.mu.Unlock()
		bad()
		return
	}
	e.tries++
	h := otpHash(phone, code)
	match := subtle.ConstantTimeCompare(h[:], e.hash[:]) == 1
	if match || e.tries >= otpMaxTries {
		delete(otps.m, phone) // a code works once, and dies after too many wrong guesses
	}
	otps.mu.Unlock()
	if !match {
		bad()
		return
	}
	u, ok := a.db.adminByPhone(phone)
	if !ok {
		bad()
		return
	}
	tok, exp, err := a.db.newSession(u.ID)
	if err != nil {
		jerr(w, 500, "could not sign in")
		return
	}
	a.setSessionCookie(w, r, tok, exp)
	log.Printf("admin %q signed in with OTP", u.Username)
	writeJSON(w, 200, map[string]any{"user": u})
}

// adminPasswordLogin: email + password for admin accounts that have an email saved.
func (a *App) adminPasswordLogin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Password string }
	if !readJSON(w, r, &in, 2048) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if a.tooMany(w, "adm-ip:"+a.clientIP(r)) || a.tooMany(w, "adm-em:"+email) {
		return
	}
	var u User
	var salt, hash []byte
	err := a.db.QueryRow(`SELECT id,username,name,class_name,role,pw_salt,pw_hash FROM users WHERE role='admin' AND email<>'' AND email=?`, email).
		Scan(&u.ID, &u.Username, &u.Name, &u.Class, &u.Role, &salt, &hash)
	if err != nil { // unknown email: spend the same time so emails can't be probed
		hashPassword(in.Password, make([]byte, 16))
		jerr(w, 401, "wrong email or password")
		return
	}
	got, err := hashPassword(in.Password, salt)
	if err != nil || subtle.ConstantTimeCompare(got, hash) != 1 {
		jerr(w, 401, "wrong email or password")
		return
	}
	tok, exp, err := a.db.newSession(u.ID)
	if err != nil {
		jerr(w, 500, "could not sign in")
		return
	}
	a.setSessionCookie(w, r, tok, exp)
	log.Printf("admin %q signed in with email", u.Username)
	writeJSON(w, 200, map[string]any{"user": u})
}
