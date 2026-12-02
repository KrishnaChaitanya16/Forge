package gateway

import (
	"io"
	"net/http"
	"strings"
)

// buildHTMLResponse wraps a string as a *http.Response with text/html content type.
func buildHTMLResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// copyBody reads the response body into a strings.Builder and closes it.
func copyBody(resp *http.Response, out *strings.Builder) (int64, error) {
	defer resp.Body.Close()
	return io.Copy(out, resp.Body)
}
