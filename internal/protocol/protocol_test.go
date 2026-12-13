/*
Copyright 2026 The muster Authors.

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

package protocol

import (
	"encoding/json"
	"testing"
)

func TestRequestResponseRoundTrip(t *testing.T) {
	req := Request{
		ID:        "req-1",
		Op:        OpSessionSpawn,
		ProjectID: "alpha",
		Teammate:  "reviewer",
		Harness:   "claude",
		Rows:      30,
		Cols:      100,
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Request
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Op != OpSessionSpawn || decoded.ProjectID != "alpha" || decoded.Teammate != "reviewer" {
		t.Fatalf("unexpected decoded request: %+v", decoded)
	}
}
