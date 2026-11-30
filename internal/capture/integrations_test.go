package capture

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv("STOOLS_FAKE_OCR"); mode != "" {
		if mode == "wait" {
			time.Sleep(20 * time.Second)
			os.Exit(0)
		}
		data, _ := io.ReadAll(os.Stdin)
		if string(data) != "fake PNG" || len(os.Args) != 5 || os.Args[1] != "stdin" || os.Args[2] != "stdout" {
			os.Exit(2)
		}
		fmt.Print("识别结果\n")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestLocalUploadProtocolEscapesBase64(t *testing.T) {
	png := []byte{0xfb, 0xef, 0xff}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Error("wrong method")
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Form.Get("base64") != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png) || r.Form.Get("bed") != "my & bed" || r.Form.Get("autoCopy") != "true" {
			t.Errorf("bad form: %v", r.Form)
		}
		fmt.Fprint(w, "https://example.test/image.png")
	}))
	defer server.Close()
	_, portText, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	port, _ := strconv.Atoi(portText)
	got, err := Upload(context.Background(), png, port, "my & bed")
	if err != nil || got != "https://example.test/image.png" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestUploadRejectsErrorAndRedirect(t *testing.T) {
	for _, code := range []int{302, 500} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "http://example.invalid")
			w.WriteHeader(code)
		}))
		_, portText, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
		port, _ := strconv.Atoi(portText)
		if _, err := Upload(context.Background(), []byte("png"), port, ""); err == nil {
			t.Fatalf("accepted status %d", code)
		}
		server.Close()
	}
}

func TestOCRSubprocessAndCancellation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STOOLS_FAKE_OCR", "success")
	result, err := OCR(context.Background(), []byte("fake PNG"), exe, "chi_sim+eng")
	if err != nil || result != "识别结果" {
		t.Fatalf("%q %v", result, err)
	}
	t.Setenv("STOOLS_FAKE_OCR", "wait")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := OCR(ctx, nil, exe, "eng"); err == nil {
		t.Fatal("OCR cancellation ignored")
	}
	if _, err := OCR(context.Background(), nil, exe, "eng;bad"); err == nil {
		t.Fatal("invalid language accepted")
	}
}
