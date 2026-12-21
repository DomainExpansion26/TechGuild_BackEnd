package mailer

import (
	"crypto/tls"
	"fmt"
	"html"
	"net"
	"net/smtp"
	"net/url"
	"strings"
	"time"

	"techguild-backend/config"

	"github.com/google/uuid"
)

// sanitizeHeader strips CR/LF to prevent SMTP header injection.
func sanitizeHeader(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return s
}

// sendEmail is the single internal function all email senders use.
func sendEmail(cfg *config.Config, toEmail, subject, htmlBody string) error {
	from := cfg.SMTPEmail
	password := cfg.SMTPPassword
	host := cfg.SMTPHost
	port := cfg.SMTPPort

	if from == "" || password == "" || host == "" || port == "" {
		return fmt.Errorf("smtp config missing: check SMTP_EMAIL/SMTP_PASSWORD/SMTP_HOST/SMTP_PORT")
	}

	toEmail = sanitizeHeader(toEmail)
	subject = sanitizeHeader(subject)

	auth := smtp.PlainAuth("", from, password, host)

	headers := fmt.Sprintf(
		"From: TechGuild <%s>\r\n"+
			"To: %s\r\n"+
			"Subject: %s\r\n"+
			"Date: %s\r\n"+
			"Message-ID: <%s@techguild.com>\r\n"+
			"MIME-Version: 1.0\r\n"+
			"Content-Type: text/html; charset=\"UTF-8\"\r\n\r\n",
		from, toEmail, subject, time.Now().Format(time.RFC1123Z), uuid.New().String(),
	)

	message := []byte(headers + htmlBody)

	// return smtp.SendMail(host+":"+port, auth, from, []string{toEmail}, message)
	const smtpTimeout = 10 * time.Second

	address := net.JoinHostPort(host, port)

	// establish TCP connection to TCP with a dial timeout
	conn, err := net.DialTimeout("tcp", address, smtpTimeout)
	if err != nil {
		return fmt.Errorf("Failed to connect to SMTP server: %w", err)
	}
	defer conn.Close()

	// set deadline for SMTP operations and TLS connection
	if err := conn.SetDeadline(time.Now().Add(smtpTimeout)); err != nil {
		return fmt.Errorf("Failed to set timeout deadline : %w", err)
	}

	// create SMTP client using the established connection
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("Failed to create SMTP client: %w", err)
	}
	defer client.Close()

	// upgrade connection to tls using starttls
	// 1. Initially established TCP connection
	// 2. SMTP server confirms that it support STARTTLS
	// 3. Connection TLS upgrades into encryption
	if ok, _ := client.Extension("STARTTLS"); !ok {
		return fmt.Errorf("SMTP server does not support STARTTLS")
	}

	// ServerName used for the verification of the TLS certificate
	tlsConfig := &tls.Config{
		ServerName: host,
	}

	if err := client.StartTLS(tlsConfig); err != nil {
		return fmt.Errorf("SMTP TLS handshake failed : %w", err)
	}

	// set a fresh deadline for authentication and sending
	if err := conn.SetDeadline(time.Now().Add(smtpTimeout)); err != nil {
		return fmt.Errorf("Failed to set SMTP deadline : %w", err)
	}

	// authenticate with smpt
	if err := client.Auth(auth); err != nil {
		return fmt.Errorf("SMTP authentication failed : %w", err)
	}

	// sender and receipient
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("SMTP mail command failed : %w", err)
	}

	if err := client.Rcpt(toEmail); err != nil {
		return fmt.Errorf("SMTP sender command failed : %w", err)
	}

	// start email data transmission
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP data command failed : %w", err)
	}

	if _, err := writer.Write(message); err != nil {
		_ = writer.Close()
		return fmt.Errorf("Failed to write email : %w", err)
	}

	if err := writer.Close(); err != nil {
		return fmt.Errorf("Failed to send email : %w", err)
	}

	// gracefully close smtp session
	if err := client.Quit(); err != nil {
		return fmt.Errorf("Failed to quit SMTP : %w", err)
	}

	return nil
}

func SendVerificationEmail(cfg *config.Config, toEmail string, token string) error {
	frontendURL := strings.TrimRight(cfg.FrontendURL, "/")
	verificationURL := fmt.Sprintf(
		"%s/verify-email?token=%s",
		frontendURL,
		url.QueryEscape(token),
	)

	body := fmt.Sprintf(`
		<html>
		<body style="font-family: Arial, sans-serif;">
			<h2>Welcome to TechGuild</h2>
			<p>Thank you for registering.</p>
			<p>Please click the button below to verify your email address.</p>
			<a href="%s"
			style="background:#2563eb;color:white;padding:12px 20px;text-decoration:none;border-radius:6px;">
				Verify Email
			</a>
			<br><br>
			<p>If you didn't create this account, you can safely ignore this email.</p>
			<br>
			<p>Regards,<br>TechGuild Team</p>
		</body>
		</html>
	`, verificationURL)

	return sendEmail(cfg, toEmail, "Verify your TechGuild Email", body)
}

func SendEmailChangeVerificationEmail(cfg *config.Config, toEmail string, token string) error {
	frontendURL := strings.TrimRight(cfg.FrontendURL, "/")
	verificationURL := fmt.Sprintf(
		"%s/settings/account/email/verify?token=%s",
		frontendURL,
		url.QueryEscape(token),
	)

	body := fmt.Sprintf(`
		<html>
		<body style="font-family: Arial, sans-serif;">
			<h2>Verify Your New Email Address</h2>
			<p>You requested to change the email address on your TechGuild account.</p>
			<p>Please click the button below to confirm your new email address.</p>
			<a href="%s"
			style="background:#2563eb;color:white;padding:12px 20px;text-decoration:none;border-radius:6px;">
				Verify New Email
			</a>
			<br><br>
			<p>If you did not request this change, you can safely ignore this email.</p>
			<br>
			<p>Regards,<br>TechGuild Team</p>
		</body>
		</html>
	`, verificationURL)

	return sendEmail(cfg, toEmail, "Verify your new TechGuild Email", body)
}

func SendResetPasswordEmail(cfg *config.Config, toEmail string, token string) error {
	frontendURL := strings.TrimRight(cfg.FrontendURL, "/")
	resetLink := fmt.Sprintf("%s/reset-password?token=%s", frontendURL, url.QueryEscape(token))

	body := fmt.Sprintf(`
		<html>
		<body style="font-family: Arial, sans-serif;">
			<h2>Password Reset Requested</h2>
			<p>Click the link below to reset your password:</p>
			<a href="%s"
			style="background:#2563eb;color:white;padding:12px 20px;text-decoration:none;border-radius:6px;">
				Reset Password
			</a>
			<br><br>
			<p>This link is valid for 30 minutes.</p>
			<p>If you did not request this, please ignore this email.</p>
			<br>
			<p>Regards,<br>TechGuild Team</p>
		</body>
		</html>
	`, resetLink)

	return sendEmail(cfg, toEmail, "TechGuild Password Reset", body)
}

func SendDataExportEmail(cfg *config.Config, toEmail string, firstName string, downloadURL string) error {
	safeName := html.EscapeString(firstName)

	body := fmt.Sprintf(`
		<html>
		<body style="font-family: Arial, sans-serif;">
			<h2>Your Data Export is Ready</h2>
			<p>Hi %s,</p>
			<p>Your TechGuild data export has been generated. Click the button below to download your data.</p>
			<a href="%s"
			style="background:#2563eb;color:white;padding:12px 20px;text-decoration:none;border-radius:6px;">
				Download My Data
			</a>
			<br><br>
			<p>This file contains all your personal data stored on TechGuild including your profile, account info, and activity.</p>
			<p>If you did not request this export, please contact support immediately.</p>
			<br>
			<p>Regards,<br>TechGuild Team</p>
		</body>
		</html>
	`, safeName, downloadURL)

	return sendEmail(cfg, toEmail, "Your TechGuild Data Export is Ready", body)
}
