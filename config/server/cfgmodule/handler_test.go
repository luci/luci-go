// Copyright 2017 The LUCI Authors.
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

package cfgmodule

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/gzip"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/proto/config"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	"go.chromium.org/luci/config/validation"
)

func TestConsumerServer(t *testing.T) {
	t.Parallel()

	const configSA = "luci-config-service@luci-config.iam.gserviceaccount.com"
	setup := func() (context.Context, *validation.RuleSet, ConsumerServer) {
		authState := &authtest.FakeState{
			Identity: "user:" + configSA,
		}
		ctx := authtest.MockAuthConfig(context.Background())
		ctx = auth.WithState(ctx, authState)
		rules := validation.NewRuleSet()
		srv := ConsumerServer{
			Rules: rules,
			GetConfigServiceAccountFn: func(ctx context.Context) (string, error) {
				return configSA, nil
			},
		}
		return ctx, rules, srv
	}

	t.Run("Check caller", func(t *testing.T) {
		t.Run("Allow LUCI Config service account", func(t *testing.T) {
			ctx, _, srv := setup()
			_, err := srv.GetMetadata(ctx, &emptypb.Empty{})
			assert.Loosely(t, err, should.BeNil)
		})
		t.Run("Allow Admin group", func(t *testing.T) {
			ctx, _, srv := setup()
			authState := &authtest.FakeState{
				Identity:       "user:someone@example.com",
				IdentityGroups: []string{adminGroup},
			}
			ctx = auth.WithState(ctx, authState)
			_, err := srv.GetMetadata(ctx, &emptypb.Empty{})
			assert.Loosely(t, err, should.BeNil)
		})
		t.Run("Disallow", func(t *testing.T) {
			check := func(t testing.TB, authState *authtest.FakeState) {
				t.Helper()
				ctx, _, srv := setup()
				ctx = auth.WithState(ctx, authState)
				_, err := srv.GetMetadata(ctx, &emptypb.Empty{})
				assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied), truth.LineContext())
			}

			t.Run("Non-admin users", func(t *testing.T) {
				check(t, &authtest.FakeState{
					Identity: "user:someone@example.com",
				})
			})
			t.Run("Anonymous", func(t *testing.T) {
				check(t, &authtest.FakeState{
					Identity: identity.AnonymousIdentity,
				})
			})
		})
	})

	t.Run("GetMetadata", func(t *testing.T) {
		ctx, rules, srv := setup()
		rules.Add("configSet", "path", nil)
		res, err := srv.GetMetadata(ctx, &emptypb.Empty{})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match(&config.ServiceMetadata{
			ConfigPatterns: []*config.ConfigPattern{
				{
					ConfigSet: "exact:configSet",
					Path:      "exact:path",
				},
			},
		}))
	})

	t.Run("ValidateConfig", func(t *testing.T) {
		const configSet = "project/xyz"

		type validateFixture struct {
			ctx             context.Context
			rules           *validation.RuleSet
			srv             ConsumerServer
			ts              *httptest.Server
			addRule         func(path string)
			addFileToRemote func(path string, data []byte, compress bool)
		}

		setupValidate := func(t *testing.T) validateFixture {
			t.Helper()
			ctx, rules, srv := setup()
			addRule := func(path string) {
				rules.Add(configSet, path, func(ctx *validation.Context, configSet, path string, content []byte) error {
					if bytes.Contains(content, []byte("good")) {
						return nil
					}
					if bytes.Contains(content, []byte("error")) {
						ctx.Errorf("blocking error")
					}
					if bytes.Contains(content, []byte("warning")) {
						ctx.Warningf("diagnostic warning")
					}
					return nil
				})
			}
			resources := map[string]struct {
				data    []byte
				gzipped bool
			}{}

			addFileToRemote := func(path string, data []byte, compress bool) {
				t.Helper()
				if compress {
					var b bytes.Buffer
					gw := gzip.NewWriter(&b)
					_, err := gw.Write(data)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, gw.Close(), should.BeNil)
					data = b.Bytes()
				}
				resources[path] = struct {
					data    []byte
					gzipped bool
				}{
					data:    data,
					gzipped: compress,
				}
			}

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimLeft(r.RequestURI, "/")
				var resp []byte
				switch resource, ok := resources[path]; {
				case !ok:
					http.Error(w, fmt.Sprintf("Unknown resource %q", path), http.StatusNotFound)
				case r.Header.Get("Accept-Encoding") == "gzip" && resource.gzipped:
					w.Header().Add("Content-Encoding", "gzip")
					resp = resource.data
				case resource.gzipped:
					gr, err := gzip.NewReader(bytes.NewBuffer(resource.data))
					if err != nil {
						http.Error(w, fmt.Sprintf("failed to create reader %s", err), http.StatusInternalServerError)
						return
					}
					defer func() { _ = gr.Close() }()
					resp, err = io.ReadAll(gr)
					if err != nil {
						http.Error(w, fmt.Sprintf("failed to read data %s", err), http.StatusInternalServerError)
						return
					}
				default:
					resp = resource.data
				}
				_, err := w.Write(resp)
				if err != nil {
					panic(err)
				}
			}))
			t.Cleanup(ts.Close)

			return validateFixture{
				ctx:             ctx,
				rules:           rules,
				srv:             srv,
				ts:              ts,
				addRule:         addRule,
				addFileToRemote: addFileToRemote,
			}
		}

		t.Run("Single file", func(t *testing.T) {
			const path = "some_file.cfg"
			setupSingleFile := func(t *testing.T) (validateFixture, *config.ValidateConfigsRequest_File, *config.ValidateConfigsRequest) {
				t.Helper()
				f := setupValidate(t)
				f.addRule(path)
				file := &config.ValidateConfigsRequest_File{
					Path: path,
				}
				req := &config.ValidateConfigsRequest{
					ConfigSet: configSet,
					Files: &config.ValidateConfigsRequest_Files{
						Files: []*config.ValidateConfigsRequest_File{
							file,
						},
					},
				}
				return f, file, req
			}

			t.Run("Pass validation", func(t *testing.T) {
				check := func(t testing.TB, f validateFixture, req *config.ValidateConfigsRequest) {
					t.Helper()
					res, err := f.srv.ValidateConfigs(f.ctx, req)
					assert.Loosely(t, err, should.BeNil, truth.LineContext())
					assert.Loosely(t, res.GetMessages(), should.BeEmpty, truth.LineContext())
				}
				t.Run("With raw content", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					file.Content = &config.ValidateConfigsRequest_File_RawContent{
						RawContent: []byte("good config"),
					}
					check(t, f, req)
				})
				t.Run("With signed url", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					f.addFileToRemote(path, []byte("good config"), true)
					file.Content = &config.ValidateConfigsRequest_File_SignedUrl{
						SignedUrl: fmt.Sprintf("%s/%s", f.ts.URL, path),
					}
					check(t, f, req)
				})
			})
			t.Run("With error", func(t *testing.T) {
				check := func(t testing.TB, f validateFixture, req *config.ValidateConfigsRequest) {
					t.Helper()
					res, err := f.srv.ValidateConfigs(f.ctx, req)
					assert.Loosely(t, err, should.BeNil, truth.LineContext())
					assert.Loosely(t, res, should.Match(&config.ValidationResult{
						Messages: []*config.ValidationResult_Message{
							{
								Path:     path,
								Text:     "in \"some_file.cfg\": blocking error",
								Severity: config.ValidationResult_ERROR,
							},
						},
					}), truth.LineContext())
				}
				t.Run("With raw content", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					file.Content = &config.ValidateConfigsRequest_File_RawContent{
						RawContent: []byte("config with error"),
					}
					check(t, f, req)
				})
				t.Run("With signed url", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					f.addFileToRemote(path, []byte("config with error"), true)
					file.Content = &config.ValidateConfigsRequest_File_SignedUrl{
						SignedUrl: fmt.Sprintf("%s/%s", f.ts.URL, path),
					}
					check(t, f, req)
				})
			})
			t.Run("With warning", func(t *testing.T) {
				check := func(t testing.TB, f validateFixture, req *config.ValidateConfigsRequest) {
					t.Helper()
					res, err := f.srv.ValidateConfigs(f.ctx, req)
					assert.Loosely(t, err, should.BeNil, truth.LineContext())
					assert.Loosely(t, res, should.Match(&config.ValidationResult{
						Messages: []*config.ValidationResult_Message{
							{
								Path:     path,
								Text:     "in \"some_file.cfg\": diagnostic warning",
								Severity: config.ValidationResult_WARNING,
							},
						},
					}), truth.LineContext())
				}
				t.Run("With raw content", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					file.Content = &config.ValidateConfigsRequest_File_RawContent{
						RawContent: []byte("config with warning"),
					}
					check(t, f, req)
				})
				t.Run("With signed url", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					f.addFileToRemote(path, []byte("config with warning"), true)
					file.Content = &config.ValidateConfigsRequest_File_SignedUrl{
						SignedUrl: fmt.Sprintf("%s/%s", f.ts.URL, path),
					}
					check(t, f, req)
				})
			})
			t.Run("With both", func(t *testing.T) {
				check := func(t testing.TB, f validateFixture, req *config.ValidateConfigsRequest) {
					t.Helper()
					res, err := f.srv.ValidateConfigs(f.ctx, req)
					assert.Loosely(t, err, should.BeNil, truth.LineContext())
					assert.Loosely(t, res, should.Match(&config.ValidationResult{
						Messages: []*config.ValidationResult_Message{
							{
								Path:     path,
								Text:     "in \"some_file.cfg\": blocking error",
								Severity: config.ValidationResult_ERROR,
							},
							{
								Path:     path,
								Text:     "in \"some_file.cfg\": diagnostic warning",
								Severity: config.ValidationResult_WARNING,
							},
						},
					}), truth.LineContext())
				}
				t.Run("With raw content", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					file.Content = &config.ValidateConfigsRequest_File_RawContent{
						RawContent: []byte("config with error and warning"),
					}
					check(t, f, req)
				})
				t.Run("With signed url", func(t *testing.T) {
					f, file, req := setupSingleFile(t)
					f.addFileToRemote(path, []byte("config with error and warning"), true)
					file.Content = &config.ValidateConfigsRequest_File_SignedUrl{
						SignedUrl: fmt.Sprintf("%s/%s", f.ts.URL, path),
					}
					check(t, f, req)
				})
			})

			t.Run("Signed Url not found", func(t *testing.T) {
				f, file, req := setupSingleFile(t)
				// Without adding the file to remote
				file.Content = &config.ValidateConfigsRequest_File_SignedUrl{
					SignedUrl: fmt.Sprintf("%s/%s", f.ts.URL, path),
				}
				res, err := f.srv.ValidateConfigs(f.ctx, req)
				grpcStatus, ok := status.FromError(err)
				assert.Loosely(t, ok, should.BeTrue)
				assert.That(t, grpcStatus.Code(), should.Equal(codes.Internal))
				assert.That(t, grpcStatus.Message(), should.ContainSubstring("Unknown resource"))
				assert.Loosely(t, res, should.BeNil)
			})
		})

		t.Run("Multiple files", func(t *testing.T) {
			f := setupValidate(t)
			f.addRule("foo.cfg")
			f.addRule("bar.cfg")
			f.addRule("baz.cfg")
			fileFoo := &config.ValidateConfigsRequest_File{
				Path: "foo.cfg",
				Content: &config.ValidateConfigsRequest_File_RawContent{
					RawContent: []byte("error"),
				},
			}
			f.addFileToRemote("bar.cfg", []byte("good config"), true)
			fileBar := &config.ValidateConfigsRequest_File{
				Path: "bar.cfg",
				Content: &config.ValidateConfigsRequest_File_SignedUrl{
					SignedUrl: f.ts.URL + "/bar.cfg",
				},
			}
			f.addFileToRemote("baz.cfg", []byte("warning and error"), false) // not compressed at rest
			fileBaz := &config.ValidateConfigsRequest_File{
				Path: "baz.cfg",
				Content: &config.ValidateConfigsRequest_File_SignedUrl{
					SignedUrl: f.ts.URL + "/baz.cfg",
				},
			}

			req := &config.ValidateConfigsRequest{
				ConfigSet: configSet,
				Files: &config.ValidateConfigsRequest_Files{
					Files: []*config.ValidateConfigsRequest_File{
						fileFoo, fileBar, fileBaz,
					},
				},
			}

			res, err := f.srv.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res, should.Match(&config.ValidationResult{
				Messages: []*config.ValidationResult_Message{
					{
						Path:     "foo.cfg",
						Text:     "in \"foo.cfg\": blocking error",
						Severity: config.ValidationResult_ERROR,
					},
					{
						Path:     "baz.cfg",
						Text:     "in \"baz.cfg\": blocking error",
						Severity: config.ValidationResult_ERROR,
					},
					{
						Path:     "baz.cfg",
						Text:     "in \"baz.cfg\": diagnostic warning",
						Severity: config.ValidationResult_WARNING,
					},
				},
			}))
		})

		t.Run("Multi-file rule cross-file validation", func(t *testing.T) {
			f := setupValidate(t)
			f.rules.AddMulti(configSet, []string{"main.cfg", "regex:sub/.*\\.cfg"}, func(vc *validation.Context, cs string, files map[string][]byte) error {
				ref := string(files["main.cfg"])
				if _, ok := files[ref]; !ok {
					vc.SetFile("main.cfg")
					vc.Errorf("referenced file %q is missing", ref)
				}
				return nil
			})

			req := &config.ValidateConfigsRequest{
				ConfigSet: configSet,
				Files: &config.ValidateConfigsRequest_Files{
					Files: []*config.ValidateConfigsRequest_File{
						{
							Path: "main.cfg",
							Content: &config.ValidateConfigsRequest_File_RawContent{
								RawContent: []byte("sub/missing.cfg"),
							},
						},
						{
							Path: "sub/present.cfg",
							Content: &config.ValidateConfigsRequest_File_RawContent{
								RawContent: []byte("ok"),
							},
						},
						{
							// Uncovered file with a non-existent signed URL must not be fetched.
							Path: "unmatched.cfg",
							Content: &config.ValidateConfigsRequest_File_SignedUrl{
								SignedUrl: f.ts.URL + "/unmatched_404.cfg",
							},
						},
					},
				},
			}

			res, err := f.srv.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res, should.Match(&config.ValidationResult{
				Messages: []*config.ValidationResult_Message{
					{
						Path:     "main.cfg",
						Text:     `in "main.cfg": referenced file "sub/missing.cfg" is missing`,
						Severity: config.ValidationResult_ERROR,
					},
				},
			}))
		})

		t.Run("Duplicate file paths", func(t *testing.T) {
			f := setupValidate(t)
			req := &config.ValidateConfigsRequest{
				ConfigSet: configSet,
				Files: &config.ValidateConfigsRequest_Files{
					Files: []*config.ValidateConfigsRequest_File{
						{
							Path: "foo.cfg",
							Content: &config.ValidateConfigsRequest_File_RawContent{
								RawContent: []byte("good"),
							},
						},
						{
							Path: "foo.cfg",
							Content: &config.ValidateConfigsRequest_File_RawContent{
								RawContent: []byte("error"),
							},
						},
					},
				},
			}

			res, err := f.srv.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("duplicate path"))
		})
	})
}
