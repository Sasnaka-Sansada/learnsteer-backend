package email

import (
	"crypto/tls"
	"fmt"
	"html"
	"log"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// ResetEmailSender is the function used to send password reset emails.
// It can be overridden in tests to avoid making real network calls.
var ResetEmailSender = sendPasswordResetEmailSMTP

// smtpTimeout bounds the total time spent connecting, handshaking, and sending an email.
var smtpTimeout = 10 * time.Second

// IsProduction returns true when the service is running in release/production mode.
func IsProduction() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("GIN_MODE")), "release") {
		return true
	}
	for _, key := range []string{"APP_ENV", "ENV", "GO_ENV"} {
		v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
		if v == "production" || v == "prod" {
			return true
		}
	}
	return false
}

// SendPasswordResetEmail dispatches a password reset email containing resetLink.
func SendPasswordResetEmail(toEmail, firstName, resetLink string) error {
	return ResetEmailSender(toEmail, firstName, resetLink)
}

func buildPasswordResetHTML(firstName, resetLink string) string {
	name := strings.TrimSpace(firstName)
	if name == "" {
		name = "Student"
	}
	escapedName := html.EscapeString(name)
	escapedLink := html.EscapeString(resetLink)

	return fmt.Sprintf(`<!DOCTYPE html>
<html>
<body style="font-family: Arial, sans-serif; line-height: 1.6; color: #1f2937;">
  <div style="max-width: 560px; margin: 0 auto; padding: 24px; border: 1px solid #e5e7eb; border-radius: 8px;">
    <h2 style="margin-top: 0; color: #111827;">Password Reset Request</h2>
    <p>Hi %s,</p>
    <p>We received a request to reset your LearnSteer password. Click the button below to choose a new password:</p>
    <p style="margin: 24px 0;">
      <a href="%s" style="background-color: #2563eb; color: #ffffff; padding: 12px 20px; text-decoration: none; border-radius: 6px; font-weight: 600; display: inline-block;">Reset Password</a>
    </p>
    <p style="font-size: 14px; color: #4b5563;">Or copy and paste this link into your browser:<br><a href="%s">%s</a></p>
    <p style="font-size: 13px; color: #6b7280;">This link expires in 15 minutes and can only be used once. If you did not request a password reset, you can safely ignore this email.</p>
  </div>
</body>
</html>`, escapedName, escapedLink, escapedLink, escapedLink)
}

func sanitizeHeader(value string) string {
	r := strings.NewReplacer("\r", "", "\n", "")
	return r.Replace(strings.TrimSpace(value))
}

func sendPasswordResetEmailSMTP(toEmail, firstName, resetLink string) error {
	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	user := strings.TrimSpace(os.Getenv("SMTP_USER"))
	pass := os.Getenv("SMTP_PASSWORD")
	from := sanitizeHeader(os.Getenv("SMTP_FROM"))
	cleanTo := sanitizeHeader(toEmail)

	if port == "" {
		port = "587"
	}
	if from == "" {
		from = sanitizeHeader(user)
	}

	// Only allow the console fallback outside production.
	if host == "" || user == "" || pass == "" {
		if IsProduction() {
			return fmt.Errorf("SMTP is not configured (SMTP_HOST/SMTP_USER/SMTP_PASSWORD required in production)")
		}
		log.Printf("⚠️ SMTP not configured (SMTP_HOST/SMTP_USER/SMTP_PASSWORD missing). Dev reset link for %s: %s", cleanTo, resetLink)
		return nil
	}

	subject := "Reset Your LearnSteer Password"
	body := buildPasswordResetHTML(firstName, resetLink)

	msg := strings.Join([]string{
		fmt.Sprintf("From: %s", from),
		fmt.Sprintf("To: %s", cleanTo),
		fmt.Sprintf("Subject: %s", subject),
		"MIME-Version: 1.0",
		"Content-Type: text/html; charset=\"UTF-8\"",
		"",
		body,
	}, "\r\n")

	envelopeFrom := from
	if parsed, err := mail.ParseAddress(from); err == nil && parsed.Address != "" {
		envelopeFrom = parsed.Address
	}

	addr := net.JoinHostPort(host, port)
	auth := smtp.PlainAuth("", user, pass, host)
	if err := sendMailWithTimeout(addr, host, port, auth, envelopeFrom, []string{cleanTo}, []byte(msg), smtpTimeout); err != nil {
		return fmt.Errorf("failed to send reset email via SMTP: %w", err)
	}
	log.Printf("✅ Password reset email sent to %s", cleanTo)
	return nil
}

func sendMailWithTimeout(addr, host, port string, auth smtp.Auth, from string, to []string, msg []byte, timeout time.Duration) error {
	dialer := &net.Dialer{Timeout: timeout}
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	var conn net.Conn
	var err error
	if port == "465" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	defer conn.Close()

	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()

	if port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return err
			}
		}
	}

	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return err
		}
	}

	if err := client.Mail(from); err != nil {
		return err
	}
	for _, recipient := range to {
		if err := client.Rcpt(recipient); err != nil {
			return err
		}
	}

	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write(msg); err != nil {
		_ = writer.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}

	return client.Quit()
}
