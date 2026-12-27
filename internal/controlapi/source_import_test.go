package controlapi

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSourceMultipartLimitAndTruncation(t *testing.T) {
	const name = "香港 01.yaml"
	for _, tc := range []struct {
		name     string
		size     int
		truncate bool
		want     int
	}{
		{"issue-size", 19986, false, 201},
		{"limit", maxSourceSize, false, 201},
		{"oversize", maxSourceSize + 1, false, 400},
		{"oversize-envelope", maxSourceSize + (64 << 10), false, 400},
		{"truncated", 19986, true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newTestServer(t)
			data := []byte("\xef\xbb\xbfrules: ['MATCH,DIRECT']\r\n# 香港 ")
			data = append(data, bytes.Repeat([]byte("x"), tc.size-len(data))...)
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			if err := form.WriteField("name", name); err != nil {
				t.Fatal(err)
			}
			if err := form.WriteField("kind", "mihomo_profile"); err != nil {
				t.Fatal(err)
			}
			part, err := form.CreateFormFile("file", name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(data); err != nil {
				t.Fatal(err)
			}
			if !tc.truncate {
				if err := form.Close(); err != nil {
					t.Fatal(err)
				}
			}
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:61767/api/v1/sources", &body)
			req.Header.Set("Authorization", "Bearer "+server.token)
			req.Header.Set("Content-Type", form.FormDataContentType())
			rec := httptest.NewRecorder()
			server.Handler().ServeHTTP(rec, req)
			if req.MultipartForm != nil {
				defer req.MultipartForm.RemoveAll()
			}
			if rec.Code != tc.want {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			sources, err := server.store.Sources()
			if err != nil {
				t.Fatal(err)
			}
			if tc.want != http.StatusCreated {
				if len(sources) != 0 {
					t.Fatal("invalid upload created a source")
				}
				return
			}
			var got Source
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(sources) != 1 || !got.Valid || got.Name != name || got.Digest != fileDigestBytes(data) || got.Applied {
				t.Fatalf("invalid draft: %+v, err=%v", got, err)
			}
		})
	}
}
