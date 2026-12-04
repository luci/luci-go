// Copyright 2020 The LUCI Authors.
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

package grpcutil

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestChainUnaryServerInterceptors(t *testing.T) {
	t.Parallel()

	type unaryFixture struct {
		testResponse    *int
		testError       error
		calls           []string
		callChain       func(intr grpc.UnaryServerInterceptor, h grpc.UnaryHandler) (any, error)
		doNothing       grpc.UnaryServerInterceptor
		populateContext grpc.UnaryServerInterceptor
		checkContext    grpc.UnaryServerInterceptor
		modifyReq       grpc.UnaryServerInterceptor
		checkReq        grpc.UnaryServerInterceptor
		checkErr        grpc.UnaryServerInterceptor
		abortChain      grpc.UnaryServerInterceptor
		successHandler  grpc.UnaryHandler
		errorHandler    grpc.UnaryHandler
	}

	setup := func(t *testing.T) *unaryFixture {
		t.Helper()
		testCtxKey := "testing"
		testInfo := &grpc.UnaryServerInfo{} // constant address for assertions
		f := &unaryFixture{
			testResponse: new(int),           // constant address for assertions
			testError:    errors.New("boom"), // constant address for assertions
			calls:        []string{},
		}
		record := func(fn string) func() {
			f.calls = append(f.calls, "-> "+fn)
			return func() { f.calls = append(f.calls, "<- "+fn) }
		}

		f.callChain = func(intr grpc.UnaryServerInterceptor, h grpc.UnaryHandler) (any, error) {
			return intr(context.Background(), "request", testInfo, h)
		}

		// A "library" of interceptors used below.

		f.doNothing = func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			defer record("doNothing")()
			return handler(ctx, req)
		}

		f.populateContext = func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			defer record("populateContext")()
			return handler(context.WithValue(ctx, &testCtxKey, "value"), req)
		}

		f.checkContext = func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			defer record("checkContext")()
			assert.Loosely(t, ctx.Value(&testCtxKey), should.Equal("value"))
			return handler(ctx, req)
		}

		f.modifyReq = func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			defer record("modifyReq")()
			return handler(ctx, "modified request")
		}

		f.checkReq = func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			defer record("checkReq")()
			assert.Loosely(t, req.(string), should.Equal("modified request"))
			return handler(ctx, req)
		}

		f.checkErr = func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			defer record("checkErr")()
			resp, err := handler(ctx, req)
			assert.Loosely(t, err, should.Equal(f.testError))
			return resp, err
		}

		f.abortChain = func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			defer record("abortChain")()
			return nil, f.testError
		}

		f.successHandler = func(ctx context.Context, req any) (any, error) {
			defer record("successHandler")()
			return f.testResponse, nil
		}

		f.errorHandler = func(ctx context.Context, req any) (any, error) {
			defer record("errorHandler")()
			return nil, f.testError
		}

		return f
	}

	t.Run("Noop chain", func(t *testing.T) {
		f := setup(t)
		resp, err := f.callChain(ChainUnaryServerInterceptors(nil, nil), f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Equal(f.testResponse))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> successHandler",
			"<- successHandler",
		}))
	})

	t.Run("One link chain", func(t *testing.T) {
		f := setup(t)
		resp, err := f.callChain(ChainUnaryServerInterceptors(f.doNothing), f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Equal(f.testResponse))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> successHandler",
			"<- successHandler",
			"<- doNothing",
		}))
	})

	t.Run("Nils are OK", func(t *testing.T) {
		f := setup(t)
		resp, err := f.callChain(ChainUnaryServerInterceptors(nil, f.doNothing, nil, nil), f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Equal(f.testResponse))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> successHandler",
			"<- successHandler",
			"<- doNothing",
		}))
	})

	t.Run("Changes propagate", func(t *testing.T) {
		f := setup(t)
		chain := ChainUnaryServerInterceptors(
			f.populateContext,
			f.modifyReq,
			f.doNothing,
			f.checkContext,
			f.checkReq,
		)
		resp, err := f.callChain(chain, f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Equal(f.testResponse))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> populateContext",
			"-> modifyReq",
			"-> doNothing",
			"-> checkContext",
			"-> checkReq",
			"-> successHandler",
			"<- successHandler",
			"<- checkReq",
			"<- checkContext",
			"<- doNothing",
			"<- modifyReq",
			"<- populateContext",
		}))
	})

	t.Run("Request error propagates", func(t *testing.T) {
		f := setup(t)
		chain := ChainUnaryServerInterceptors(
			f.doNothing,
			f.checkErr,
		)
		_, err := f.callChain(chain, f.errorHandler)
		assert.Loosely(t, err, should.Equal(f.testError))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> checkErr",
			"-> errorHandler",
			"<- errorHandler",
			"<- checkErr",
			"<- doNothing",
		}))
	})

	t.Run("Interceptor can abort the chain", func(t *testing.T) {
		f := setup(t)
		chain := ChainUnaryServerInterceptors(
			f.doNothing,
			f.abortChain,
			f.doNothing,
			f.doNothing,
			f.doNothing,
			f.doNothing,
		)
		_, err := f.callChain(chain, f.successHandler)
		assert.Loosely(t, err, should.Equal(f.testError))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> abortChain",
			"<- abortChain",
			"<- doNothing",
		}))
	})
}

func TestChainStreamServerInterceptors(t *testing.T) {
	t.Parallel()

	// Note: this is 80% copy-pasta of TestChainUnaryServerInterceptors just using
	// different types to match StreamServerInterceptor API.

	type streamFixture struct {
		testError       error
		calls           []string
		callChain       func(intr grpc.StreamServerInterceptor, h grpc.StreamHandler) error
		doNothing       grpc.StreamServerInterceptor
		populateContext grpc.StreamServerInterceptor
		checkContext    grpc.StreamServerInterceptor
		modifySrv       grpc.StreamServerInterceptor
		checkSrv        grpc.StreamServerInterceptor
		checkErr        grpc.StreamServerInterceptor
		abortChain      grpc.StreamServerInterceptor
		successHandler  grpc.StreamHandler
		errorHandler    grpc.StreamHandler
	}

	setup := func(t *testing.T) *streamFixture {
		t.Helper()
		testCtxKey := "testing"
		testInfo := &grpc.StreamServerInfo{} // constant address for assertions
		f := &streamFixture{
			testError: errors.New("boom"), // constant address for assertions
			calls:     []string{},
		}
		record := func(fn string) func() {
			f.calls = append(f.calls, "-> "+fn)
			return func() { f.calls = append(f.calls, "<- "+fn) }
		}

		f.callChain = func(intr grpc.StreamServerInterceptor, h grpc.StreamHandler) error {
			// Note: this will panic horribly when most "real" methods are called, but
			// tests call only Context() and it will be fine.
			phonyStream := &wrappedSS{nil, context.Background()}
			return intr("phony srv", phonyStream, testInfo, h)
		}

		// A "library" of interceptors used below.

		f.doNothing = func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			defer record("doNothing")()
			return handler(srv, ss)
		}

		f.populateContext = func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			defer record("populateContext")()
			return handler(srv, ModifyServerStreamContext(ss, func(ctx context.Context) context.Context {
				return context.WithValue(ctx, &testCtxKey, "value")
			}))
		}

		f.checkContext = func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			defer record("checkContext")()
			assert.Loosely(t, ss.Context().Value(&testCtxKey), should.Equal("value"))
			return handler(srv, ss)
		}

		f.modifySrv = func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			defer record("modifySrv")()
			return handler("modified srv", ss)
		}

		f.checkSrv = func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			defer record("checkSrv")()
			assert.Loosely(t, srv.(string), should.Equal("modified srv"))
			return handler(srv, ss)
		}

		f.checkErr = func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			defer record("checkErr")()
			err := handler(srv, ss)
			assert.Loosely(t, err, should.Equal(f.testError))
			return err
		}

		f.abortChain = func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			defer record("abortChain")()
			return f.testError
		}

		f.successHandler = func(srv any, ss grpc.ServerStream) error {
			defer record("successHandler")()
			return nil
		}

		f.errorHandler = func(srv any, ss grpc.ServerStream) error {
			defer record("errorHandler")()
			return f.testError
		}

		return f
	}

	t.Run("Noop chain", func(t *testing.T) {
		f := setup(t)
		err := f.callChain(ChainStreamServerInterceptors(nil, nil), f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> successHandler",
			"<- successHandler",
		}))
	})

	t.Run("One link chain", func(t *testing.T) {
		f := setup(t)
		err := f.callChain(ChainStreamServerInterceptors(f.doNothing), f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> successHandler",
			"<- successHandler",
			"<- doNothing",
		}))
	})

	t.Run("Nils are OK", func(t *testing.T) {
		f := setup(t)
		err := f.callChain(ChainStreamServerInterceptors(nil, f.doNothing, nil, nil), f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> successHandler",
			"<- successHandler",
			"<- doNothing",
		}))
	})

	t.Run("Changes propagate", func(t *testing.T) {
		f := setup(t)
		chain := ChainStreamServerInterceptors(
			f.populateContext,
			f.modifySrv,
			f.doNothing,
			f.checkContext,
			f.checkSrv,
		)
		err := f.callChain(chain, f.successHandler)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> populateContext",
			"-> modifySrv",
			"-> doNothing",
			"-> checkContext",
			"-> checkSrv",
			"-> successHandler",
			"<- successHandler",
			"<- checkSrv",
			"<- checkContext",
			"<- doNothing",
			"<- modifySrv",
			"<- populateContext",
		}))
	})

	t.Run("Request error propagates", func(t *testing.T) {
		f := setup(t)
		chain := ChainStreamServerInterceptors(
			f.doNothing,
			f.checkErr,
		)
		err := f.callChain(chain, f.errorHandler)
		assert.Loosely(t, err, should.Equal(f.testError))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> checkErr",
			"-> errorHandler",
			"<- errorHandler",
			"<- checkErr",
			"<- doNothing",
		}))
	})

	t.Run("Interceptor can abort the chain", func(t *testing.T) {
		f := setup(t)
		chain := ChainStreamServerInterceptors(
			f.doNothing,
			f.abortChain,
			f.doNothing,
			f.doNothing,
			f.doNothing,
			f.doNothing,
		)
		err := f.callChain(chain, f.successHandler)
		assert.Loosely(t, err, should.Equal(f.testError))
		assert.Loosely(t, f.calls, should.Match([]string{
			"-> doNothing",
			"-> abortChain",
			"<- abortChain",
			"<- doNothing",
		}))
	})
}

func TestUnifiedServerInterceptor(t *testing.T) {
	t.Parallel()

	type key string // to shut up golint

	unaryInfo := &grpc.UnaryServerInfo{FullMethod: "/svc/method"}
	streamInfo := &grpc.StreamServerInfo{FullMethod: "/svc/method"}

	reqBody := "request"
	resBody := "response"

	rootCtx := context.WithValue(context.Background(), key("x"), "y")
	server := &struct{}{}
	stream := &wrappedSS{nil, rootCtx}

	t.Run("Passes requests, modifies the context", func(t *testing.T) {
		makeInterceptor := func(t *testing.T) UnifiedServerInterceptor {
			t.Helper()
			return func(ctx context.Context, fullMethod string, handler func(ctx context.Context) error) error {
				assert.Loosely(t, ctx, should.Equal(rootCtx))
				assert.Loosely(t, fullMethod, should.Equal("/svc/method"))
				return handler(context.WithValue(ctx, key("key"), "val"))
			}
		}

		t.Run("Unary", func(t *testing.T) {
			u := makeInterceptor(t)
			resp, err := u.Unary()(rootCtx, &reqBody, unaryInfo, func(ctx context.Context, req any) (any, error) {
				assert.Loosely(t, ctx.Value(key("key")).(string), should.Equal("val"))
				assert.Loosely(t, req, should.Equal(&reqBody))
				return &resBody, nil
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Equal(&resBody))
		})

		t.Run("Stream", func(t *testing.T) {
			u := makeInterceptor(t)
			err := u.Stream()(server, stream, streamInfo, func(srv any, ss grpc.ServerStream) error {
				assert.Loosely(t, srv, should.Equal(server))
				assert.Loosely(t, ss.Context().Value(key("key")).(string), should.Equal("val"))
				return nil
			})
			assert.Loosely(t, err, should.BeNil)
		})
	})

	t.Run("Sees errors", func(t *testing.T) {
		retErr := status.Errorf(codes.Unknown, "boo")
		setup := func() (UnifiedServerInterceptor, *error) {
			var seenErr error
			var u UnifiedServerInterceptor = func(ctx context.Context, fullMethod string, handler func(ctx context.Context) error) error {
				seenErr = handler(ctx)
				return seenErr
			}
			return u, &seenErr
		}

		t.Run("Unary", func(t *testing.T) {
			u, seenErr := setup()
			resp, err := u.Unary()(rootCtx, &reqBody, unaryInfo, func(ctx context.Context, req any) (any, error) {
				return &resBody, retErr
			})
			assert.Loosely(t, err, should.Equal(retErr))
			assert.Loosely(t, *seenErr, should.Equal(retErr))
			assert.Loosely(t, resp, should.BeNil)
		})

		t.Run("Stream", func(t *testing.T) {
			u, seenErr := setup()
			err := u.Stream()(server, stream, streamInfo, func(srv any, ss grpc.ServerStream) error {
				return retErr
			})
			assert.Loosely(t, err, should.Equal(retErr))
			assert.Loosely(t, *seenErr, should.Equal(retErr))
		})
	})

	t.Run("Can block requests", func(t *testing.T) {
		retErr := status.Errorf(codes.Unknown, "boo")

		var u UnifiedServerInterceptor = func(ctx context.Context, fullMethod string, handler func(ctx context.Context) error) error {
			return retErr
		}

		t.Run("Unary", func(t *testing.T) {
			resp, err := u.Unary()(rootCtx, &reqBody, unaryInfo, func(ctx context.Context, req any) (any, error) {
				panic("must not be called")
			})
			assert.Loosely(t, err, should.Equal(retErr))
			assert.Loosely(t, resp, should.BeNil)
		})

		t.Run("Stream", func(t *testing.T) {
			err := u.Stream()(server, stream, streamInfo, func(srv any, ss grpc.ServerStream) error {
				panic("must not be called")
			})
			assert.Loosely(t, err, should.Equal(retErr))
		})
	})

	t.Run("Can override error", func(t *testing.T) {
		retErr := status.Errorf(codes.Unknown, "boo")

		var u UnifiedServerInterceptor = func(ctx context.Context, fullMethod string, handler func(ctx context.Context) error) error {
			_ = handler(ctx)
			return retErr
		}

		t.Run("Unary", func(t *testing.T) {
			resp, err := u.Unary()(rootCtx, &reqBody, unaryInfo, func(ctx context.Context, req any) (any, error) {
				return &resBody, nil
			})
			assert.Loosely(t, err, should.Equal(retErr))
			assert.Loosely(t, resp, should.BeNil)
		})

		t.Run("Stream", func(t *testing.T) {
			err := u.Stream()(server, stream, streamInfo, func(srv any, ss grpc.ServerStream) error {
				return status.Errorf(codes.Unknown, "another")
			})
			assert.Loosely(t, err, should.Equal(retErr))
		})
	})
}
