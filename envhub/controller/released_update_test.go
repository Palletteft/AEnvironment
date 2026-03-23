/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
*/

package controller

import (
	"encoding/json"
	"testing"
)

func TestValidateReleasedEnvUpdateKeys(t *testing.T) {
	cases := []struct {
		name    string
		rawJSON string
		wantErr bool
	}{
		{"tools only", `{"tools":[]}`, false},
		{"status only", `{"status":"Ready"}`, false},
		{"tools and status", `{"tools":[],"status":"Ready"}`, false},
		{"tools with mcp payload", `{"tools":[{"name":"t","inputSchema":{"type":"object"}}]}`, false},
		{"description forbidden", `{"description":"x"}`, true},
		{"mixed with tags", `{"tools":[],"tags":["a"]}`, true},
		{"empty object", `{}`, true},
		{"invalid json", `{`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var raw map[string]json.RawMessage
			err := json.Unmarshal([]byte(tc.rawJSON), &raw)
			if err != nil {
				if !tc.wantErr {
					t.Fatalf("unmarshal: %v", err)
				}
				return
			}
			err = validateReleasedEnvUpdateKeys(raw)
			if tc.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
