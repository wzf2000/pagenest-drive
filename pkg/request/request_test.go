package request

import (
	"context"
	"errors"
	"io"
	"io/ioutil"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/stretchr/testify/assert"
	testMock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type requestTestConfig struct {
	conf.ConfigProvider
}

func (requestTestConfig) System() *conf.System {
	return &conf.System{Mode: conf.MasterMode}
}

type ClientMock struct {
	testMock.Mock
}

func (m ClientMock) Request(method, target string, body io.Reader, opts ...Option) *Response {
	args := m.Called(method, target, body, opts)
	return args.Get(0).(*Response)
}

func TestWithTimeout(t *testing.T) {
	asserts := assert.New(t)
	options := newDefaultOption()
	WithTimeout(time.Duration(5) * time.Second).apply(options)
	asserts.Equal(time.Duration(5)*time.Second, options.timeout)
}

func TestWithHeader(t *testing.T) {
	asserts := assert.New(t)
	options := newDefaultOption()
	WithHeader(map[string][]string{"Origin": []string{"123"}}).apply(options)
	asserts.Equal(http.Header{"Origin": []string{"123"}}, options.header)
}

func TestWithContentLength(t *testing.T) {
	asserts := assert.New(t)
	options := newDefaultOption()
	WithContentLength(10).apply(options)
	asserts.EqualValues(10, options.contentLength)
}

func TestWithContext(t *testing.T) {
	asserts := assert.New(t)
	options := newDefaultOption()
	WithContext(context.Background()).apply(options)
	asserts.NotNil(options.ctx)
}

func TestHTTPClient_Request(t *testing.T) {
	credential := auth.HMACAuth{SecretKey: []byte("request-test-key")}
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	client := NewClient(requestTestConfig{}, WithSlaveMeta(17), WithCredential(credential, 60),
		WithTimeout(5*time.Second), WithTransport(transport))

	t.Run("relative target without endpoint", func(t *testing.T) {
		resp := client.Request(http.MethodPost, "/test", nil)
		assert.Error(t, resp.Err)
		assert.Nil(t, resp.Response)
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/test", r.URL.Path)
		assert.Equal(t, "17", r.Header.Get(SlaveNodeIDHeader))
		assert.Empty(t, r.Header.Get("Origin"))
		switch r.Method {
		case http.MethodPost:
			assert.NoError(t, auth.CheckRequest(r.Context(), credential, r))
			payload, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, "data", string(payload))
		case http.MethodGet:
			assert.NoError(t, auth.CheckURI(r.Context(), credential, r.URL))
			assert.Zero(t, r.ContentLength)
		default:
			t.Errorf("unexpected request method %s", r.Method)
		}
		_, _ = io.WriteString(w, r.Method)
	}))
	t.Cleanup(server.Close)

	t.Run("signed POST", func(t *testing.T) {
		resp := client.Request(http.MethodPost, "/test", strings.NewReader("data"),
			WithEndpoint(server.URL), WithHeader(http.Header{"Origin": {"test-origin"}}), WithoutHeader([]string{"Origin"}))
		body, err := resp.GetResponse()
		require.NoError(t, err)
		assert.Equal(t, http.MethodPost, body)
	})

	t.Run("signed GET with context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		resp := client.Request(http.MethodGet, "/test", strings.NewReader("ignored"),
			WithEndpoint(server.URL), WithContentLength(0), WithContext(ctx))
		body, err := resp.GetResponse()
		require.NoError(t, err)
		assert.Equal(t, http.MethodGet, body)

		cancel()
		resp = client.Request(http.MethodGet, "/test", nil, WithEndpoint(server.URL), WithContext(ctx))
		assert.ErrorIs(t, resp.Err, context.Canceled)
		assert.Nil(t, resp.Response)
	})

}

func TestResponse_GetResponse(t *testing.T) {
	asserts := assert.New(t)

	// 直接返回错误
	{
		resp := Response{
			Err: errors.New("error"),
		}
		content, err := resp.GetResponse()
		asserts.Empty(content)
		asserts.Error(err)
	}

	// 正常
	{
		resp := Response{
			Response: &http.Response{Body: ioutil.NopCloser(strings.NewReader("123"))},
		}
		content, err := resp.GetResponse()
		asserts.Equal("123", content)
		asserts.NoError(err)
	}
}

func TestResponse_CheckHTTPResponse(t *testing.T) {
	asserts := assert.New(t)

	// 直接返回错误
	{
		resp := Response{
			Err: errors.New("error"),
		}
		res := resp.CheckHTTPResponse(200)
		asserts.Error(res.Err)
	}

	// 404错误
	{
		resp := Response{
			Response: &http.Response{StatusCode: 404},
		}
		res := resp.CheckHTTPResponse(200)
		asserts.Error(res.Err)
	}

	// 通过
	{
		resp := Response{
			Response: &http.Response{StatusCode: 200},
		}
		res := resp.CheckHTTPResponse(200)
		asserts.NoError(res.Err)
	}
}

func TestResponse_GetRSCloser(t *testing.T) {
	asserts := assert.New(t)

	// 直接返回错误
	{
		resp := Response{
			Err: errors.New("error"),
		}
		res, err := resp.GetRSCloser()
		asserts.Error(err)
		asserts.Nil(res)
	}

	// 正常
	{
		resp := Response{
			Response: &http.Response{ContentLength: 3, Body: ioutil.NopCloser(strings.NewReader("123"))},
		}
		res, err := resp.GetRSCloser()
		asserts.NoError(err)
		content, err := ioutil.ReadAll(res)
		asserts.NoError(err)
		asserts.Equal("123", string(content))
		offset, err := res.Seek(0, 0)
		asserts.NoError(err)
		asserts.Equal(int64(0), offset)
		offset, err = res.Seek(0, 2)
		asserts.NoError(err)
		asserts.Equal(int64(3), offset)
		_, err = res.Seek(1, 2)
		asserts.Error(err)
		asserts.NoError(res.Close())
	}

}

func TestResponse_DecodeResponse(t *testing.T) {
	asserts := assert.New(t)

	// 直接返回错误
	{
		resp := Response{Err: errors.New("error")}
		response, err := resp.DecodeResponse()
		asserts.Error(err)
		asserts.Nil(response)
	}

	// 无法解析响应
	{
		resp := Response{
			Response: &http.Response{
				Body: ioutil.NopCloser(strings.NewReader("test")),
			},
		}
		response, err := resp.DecodeResponse()
		asserts.Error(err)
		asserts.Nil(response)
	}

	// 成功
	{
		resp := Response{
			Response: &http.Response{
				Body: ioutil.NopCloser(strings.NewReader("{\"code\":0}")),
			},
		}
		response, err := resp.DecodeResponse()
		asserts.NoError(err)
		asserts.NotNil(response)
		asserts.Equal(0, response.Code)
	}
}

func TestNopRSCloser_SetFirstFakeChunk(t *testing.T) {
	asserts := assert.New(t)
	rsc := NopRSCloser{
		status: &rscStatus{},
	}
	rsc.SetFirstFakeChunk()
	asserts.True(rsc.status.IgnoreFirst)

	rsc.SetContentLength(20)
	asserts.EqualValues(20, rsc.status.Size)
}

func TestBlackHole(t *testing.T) {
	reader := strings.NewReader("TestBlackHole")
	BlackHole(reader)
	assert.Zero(t, reader.Len())
}

func TestHTTPClient_TPSLimit(t *testing.T) {
	a := assert.New(t)
	client := NewClient(requestTestConfig{}).(*HTTPClient)
	client.tpsLimiter = NewTPSLimiter()

	finished := make(chan struct{})
	go func() {
		client.Request(
			"POST",
			"/test",
			strings.NewReader(""),
			WithTPSLimit("TestHTTPClient_TPSLimit", 1, 1),
		)
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		a.Fail("Request should be finished instantly.")
	}

	finished = make(chan struct{})
	go func() {
		client.Request(
			"POST",
			"/test",
			strings.NewReader(""),
			WithTPSLimit("TestHTTPClient_TPSLimit", 1, 1),
		)
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		a.Fail("Request should be finished in 1 second.")
	}

}
