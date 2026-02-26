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

package dao

import (
	"database/sql/driver"
	"encoding/json"
	"testing"
)

func TestJSONBytes_Value(t *testing.T) {
	tests := []struct {
		name string
		j    JSONBytes
		want driver.Value
	}{
		{"nil", nil, nil},
		{"empty", JSONBytes{}, nil},
		{"valid", JSONBytes(`{"a":1}`), []byte(`{"a":1}`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.j.Value()
			if err != nil {
				t.Fatalf("Value() error = %v", err)
			}
			if tt.want == nil && got != nil {
				t.Errorf("Value() = %v, want nil", got)
			}
			if tt.want != nil {
				wantB, ok := tt.want.([]byte)
				if !ok {
					t.Fatalf("want is not []byte")
				}
				gotB, ok := got.([]byte)
				if !ok {
					t.Fatalf("got is not []byte")
				}
				if string(gotB) != string(wantB) {
					t.Errorf("Value() = %s, want %s", gotB, wantB)
				}
			}
		})
	}
}

func TestJSONBytes_Scan(t *testing.T) {
	tests := []struct {
		name    string
		value   interface{}
		want    string
		wantErr bool
	}{
		{"nil", nil, "", false},
		{"bytes", []byte(`["a","b"]`), `["a","b"]`, false},
		{"string", `{"x":1}`, `{"x":1}`, false},
		{"invalid", 123, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var j JSONBytes
			err := j.Scan(tt.value)
			if (err != nil) != tt.wantErr {
				t.Errorf("Scan() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && string(j) != tt.want {
				t.Errorf("Scan() got = %s, want %s", string(j), tt.want)
			}
		})
	}
}

func TestJSONBytes_MarshalJSON(t *testing.T) {
	tests := []struct {
		name string
		j    JSONBytes
		want string
	}{
		{"nil", nil, "null"},
		{"empty", JSONBytes{}, "null"},
		{"valid", JSONBytes(`[1,2]`), `[1,2]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.j.MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("MarshalJSON() = %s, want %s", string(got), tt.want)
			}
		})
	}
}

func TestJSONBytes_UnmarshalJSON(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		want    string
		wantErr bool
	}{
		{"valid object", []byte(`{"k":"v"}`), `{"k":"v"}`, false},
		{"valid array", []byte(`[1,2,3]`), `[1,2,3]`, false},
		{"nil pointer", nil, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var j JSONBytes
			if tt.name == "nil pointer" {
				err := (*JSONBytes)(nil).UnmarshalJSON([]byte("{}"))
				if (err != nil) != tt.wantErr {
					t.Errorf("UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
				}
				return
			}
			err := j.UnmarshalJSON(tt.data)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && string(j) != tt.want {
				t.Errorf("UnmarshalJSON() got = %s, want %s", string(j), tt.want)
			}
		})
	}
}

func TestJSONBytes_JSONRoundTrip(t *testing.T) {
	// 测试在 struct 中 JSON 序列化往返
	type Wrapper struct {
		Data JSONBytes `json:"data"`
	}
	orig := Wrapper{Data: JSONBytes(`{"tags":["rl","sandbox"]}`)}
	b, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Wrapper
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if string(decoded.Data) != string(orig.Data) {
		t.Errorf("roundtrip: got %s, want %s", string(decoded.Data), string(orig.Data))
	}
}
