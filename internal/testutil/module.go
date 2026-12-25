package testutil

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"sync"
)

var (
	modules sync.Map
	once    sync.Once
)

type fakeProxy struct{}

func (fakeProxy) RoundTrip(req *http.Request) (*http.Response, error) {
	status, body := http.StatusNotFound, []byte{}
	if data, ok := modules.Load(req.URL.Path); ok {
		status, body = http.StatusOK, data.([]byte)
	}
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    req,
	}, nil
}

// ServeModule makes http.DefaultClient serve a module zip as the Go module proxy would.
// The module path and version must be lowercase.
func ServeModule(mod, version string, files map[string]string) error {
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	for name, content := range files {
		w, err := zw.Create(mod + "@" + version + "/" + name)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(content)); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	once.Do(func() { http.DefaultClient.Transport = fakeProxy{} })
	modules.Store("/"+mod+"/@v/"+version+".zip", buf.Bytes())
	return nil
}
