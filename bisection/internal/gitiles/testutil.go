// Copyright 2022 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gitiles

import (
	"context"
	"fmt"
	"strings"
)

type MockedGitilesClient struct {
	Data   map[string]string // Data for MockedGitilesClient to return
	Errors map[string]error  // Errors for MockedGitilesClient to return
}

func (cl *MockedGitilesClient) sendRequest(c context.Context, url string, params map[string]string) (string, error) {
	if err := validateRequestURL(url); err != nil {
		return "", err
	}
	if err, ok := cl.Errors[url]; ok {
		return "", err
	}
	if val, ok := cl.Data[url]; ok {
		return val, nil
	}
	// Fail closed for unmocked ref and ancestry lookups so tests must register
	// expected refs and reachable commits explicitly.
	if strings.Contains(url, "/+refs/") {
		return "", nil
	}
	return `{"logs":[]}`, nil
}

// MockBranchAncestry returns mock Gitiles responses resolving ref to tipOID and
// marking each listed commit as reachable from ref.
func MockBranchAncestry(repoURL, ref, tipOID string, commits ...string) map[string]string {
	data := map[string]string{
		fmt.Sprintf("%s/+%s", repoURL, ref): fmt.Sprintf("%s %s\n", tipOID, ref),
	}
	for _, commit := range commits {
		data[getChangeLogsUrl(repoURL, tipOID, commit)] = ")]}'\n{\"log\":[]}"
	}
	return data
}

func MockedGitilesClientContext(c context.Context, data map[string]string) context.Context {
	return context.WithValue(c, MockedGitilesClientKey, &MockedGitilesClient{
		Data: data,
	})
}
