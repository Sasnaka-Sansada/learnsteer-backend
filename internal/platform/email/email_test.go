package email

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestBuildPasswordResetHTML_EscapesInput(t *testing.T) {
	htmlBody := buildPasswordResetHTML(`<script>alert("xss")</script>`, `https://example.com/reset?token=abc&x="1"`)

	if strings.Contains(htmlBody, "<script>") {
		t.Fatalf("expected script tag to be escaped in HTML body, got: %s", htmlBody)
	}
	if !strings.Contains(htmlBody, "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;") {
		t.Fatalf("expected escaped first name in HTML body, got: %s", htmlBody)
	}
	if strings.Contains(htmlBody, `x="1"`) {
		t.Fatalf("expected reset link quotes to be escaped in HTML body, got: %s", htmlBody)
	}
	if !strings.Contains(htmlBody, "token=abc&amp;x=&#34;1&#34;") {
		t.Fatalf("expected escaped reset link in HTML body, got: %s", htmlBody)
	}
}

func TestSendMailWithTimeout_TimesOutOnHangingServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		// Hold the connection open without sending SMTP greeting
		time.Sleep(2 * time.Second)
	}()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("failed to split host/port: %v", err)
	}

	start := time.Now()
	err = sendMailWithTimeout(ln.Addr().String(), host, port, nil, "from@example.com", []string{"to@example.com"}, []byte("test"), 250*time.Millisecond)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("expected timeout error from hanging SMTP server")
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("expected SMTP call to time out quickly, took %v", elapsed)
	}
	<-done
}

func TestSendPasswordResetEmailSMTP_RequiresConfigInProduction(t *testing.T) {
	t.Setenv("GIN_MODE", "release")
	t.Setenv("SMTP_HOST", "")
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")

	err := sendPasswordResetEmailSMTP("user@example.com", "Kasun", "https://example.com/reset?token=abc")
	if err == nil {
		t.Fatalf("expected error when SMTP is not configured in production")
	}
}
