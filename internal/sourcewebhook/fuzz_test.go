/*
Copyright 2026 KubeLease Authors.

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

package sourcewebhook

import (
	"bytes"
	"net/http"
	"testing"
)

func FuzzDecodeRequest(f *testing.F) {
	f.Add([]byte(`{"action":"create","name":"demo"}`))
	f.Add([]byte(`{"action":"expire","name":"demo","requestId":"abc"}`))
	f.Add([]byte(`{"action":"touch","name":"demo","owner":"a","team":"b"}`))
	f.Add([]byte(`{"action":"create","name":"demo","ttl":"8h"}`))
	f.Add([]byte(`not-json`))
	f.Add([]byte(``))
	f.Fuzz(func(t *testing.T, body []byte) {
		req, err := http.NewRequest(http.MethodPost, "/v1/leases", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = decodeRequest(req, 64<<10)
	})
}

func FuzzParsePullRequestEvent(f *testing.F) {
	f.Add([]byte(`{"action":"opened","number":1,"repository":{"name":"r","owner":{"login":"o"}}}`))
	f.Add([]byte(`{"action":"closed","pull_request":{"number":2,"merged":true},"repository":{"name":"r","full_name":"o/r","owner":{"login":"o"}}}`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, body []byte) {
		_, _, _ = parsePullRequestEvent(body)
	})
}

func FuzzVerifyGitHubSignature(f *testing.F) {
	f.Add([]byte("secret"), []byte(`{"ok":true}`), "sha256=00")
	f.Add([]byte(""), []byte("x"), "")
	f.Add([]byte("s"), []byte("body"), "sha256=deadbeef")
	f.Fuzz(func(t *testing.T, secret, body []byte, header string) {
		_ = VerifyGitHubSignature(secret, body, header)
	})
}
