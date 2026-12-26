package email

import (
	"fmt"
	"log"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
)

// ResetEmailSender is the function used to send password reset emails.
// It can be overridden in tests to avoid making real network calls.
var ResetEmailSender = sendPasswordResetEmailSMTP

// SendPasswordResetEmail dispatches a password reset email containing resetLink.
func SendPasswordResetEmail(toEmail, firstName, resetLink string) error {
	return ResetEmailSender(toEmail, firstName, resetLink)
}

func sendPasswordResetEmailSMTP(toEmail, firstName, resetLink string) error {
	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	user := strings.TrimSpace(os.Getenv("SMTP_USER"))
	pass := os.Getenv("SMTP_PASSWORD")
	from := strings.TrimSpace(os.Getenv("SMTP_FROM"))

	if port == "" {
		port = "587"
	}
	if from == "" {
		from = user
	}

	// Dev fallback when SMTP credentials are not yet configured
	if host == "" || user == "" || pass == "" {
		log.Printf("⚠️ SMTP not configured (SMTP_HOST/SMTP_USER/SMTP_PASSWORD missing). Dev reset link for %s: %s", toEmail, resetLink)
		return nil
	}

	name := strings.TrimSpace(firstName)
	if name == "" {
		name = "Student"
	}

	subject := "Reset Your LearnSteer Password"
	body := fmt.Sprintf(`<!DOCTYPE html>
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
</html>`, name, resetLink, resetLink, resetLink)

	msg := strings.Join([]string{
		fmt.Sprintf("From: %s", from),
		fmt.Sprintf("To: %s", toEmail),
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

	addr := fmt.Sprintf("%s:%s", host, port)
	auth := smtp.PlainAuth("", user, pass, host)
	if err := smtp.SendMail(addr, auth, envelopeFrom, []string{toEmail}, []byte(msg)); err != nil {
		return fmt.Errorf("failed to send reset email via SMTP: %w", err)
	}
	log.Printf("✅ Password reset email sent to %s", toEmail)
	return nil
}
