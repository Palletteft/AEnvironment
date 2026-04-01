/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package service

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

const cliTokenTTL = 5 * time.Minute

type cliTokenEntry struct {
	token     string
	username  string
	expiresAt time.Time
}

// CliTokenStore is an in-memory store that maps a short-lived CLI token
// to a verified Compass SSO cookie and username. Entries expire after cliTokenTTL.
type CliTokenStore struct {
	mu      sync.RWMutex
	entries map[string]*cliTokenEntry // key: cli_token value
	cookies map[string]string         // key: cli_token → cookie
}

var GlobalCliTokenStore = &CliTokenStore{
	entries: make(map[string]*cliTokenEntry),
	cookies: make(map[string]string),
}

// Issue creates a new short-lived CLI token associated with the given cookie and username.
func (s *CliTokenStore) Issue(cookie, username string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)

	s.mu.Lock()
	s.entries[token] = &cliTokenEntry{token: token, username: username, expiresAt: time.Now().Add(cliTokenTTL)}
	s.cookies[token] = cookie
	s.mu.Unlock()

	// background cleanup
	go func() {
		time.Sleep(cliTokenTTL + time.Second)
		s.mu.Lock()
		delete(s.entries, token)
		delete(s.cookies, token)
		s.mu.Unlock()
	}()

	return token
}

// Lookup returns the cookie associated with a CLI token, and whether it is valid.
func (s *CliTokenStore) Lookup(token string) (cookie string, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, exists := s.entries[token]
	if !exists || time.Now().After(entry.expiresAt) {
		return "", false
	}
	return s.cookies[token], true
}

// LookupUsername returns the username associated with a CLI token.
func (s *CliTokenStore) LookupUsername(token string) (username string, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, exists := s.entries[token]
	if !exists || time.Now().After(entry.expiresAt) {
		return "", false
	}
	return entry.username, true
}
