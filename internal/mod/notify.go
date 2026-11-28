package mod

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"sync"
	"time"
)

// Mailer sends minimal notifications to moderators. It never includes the
// reported content: only the case number, its category and a link to the
// authenticated admin page.
type Mailer struct {
	To, From, Host, Port, User, Password string
	BaseURL                              string

	mu   sync.Mutex
	sent []time.Time
	send func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
}

// MaxMailsPerHour protects the moderator inbox (and SMTP reputation) from
// a flood of severe reports, e.g. coordinated reporting.
const MaxMailsPerHour = 20

func (m *Mailer) Enabled() bool { return m != nil && m.To != "" && m.Host != "" }

// Message builds the notification. Exposed for tests.
func (m *Mailer) Message(caseID int64, category string) []byte {
	label := category
	if c, ok := CategoryByID(category); ok {
		label = c.Label
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: hlas. - závažné hlášení #%d\r\n", m.from(), m.To, caseID)
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	fmt.Fprintf(&b, "Nový závažný případ k posouzení.\r\n\r\nPřípad: #%d\r\nKategorie: %s\r\n\r\n%s/admin/case/%d\r\n\r\nObsah hlášení je dostupný pouze po přihlášení.\r\n",
		caseID, label, strings.TrimRight(m.BaseURL, "/"), caseID)
	return []byte(b.String())
}

func (m *Mailer) from() string {
	if m.From != "" {
		return m.From
	}
	return m.User
}

// Notify sends the e-mail unless the hourly limit is reached.
func (m *Mailer) Notify(caseID int64, category string) error {
	if !m.Enabled() {
		return nil
	}
	m.mu.Lock()
	now := time.Now()
	kept := m.sent[:0]
	for _, t := range m.sent {
		if now.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	m.sent = kept
	if len(m.sent) >= MaxMailsPerHour {
		m.mu.Unlock()
		return fmt.Errorf("limit e-mailů za hodinu dosažen")
	}
	m.sent = append(m.sent, now)
	m.mu.Unlock()

	addr := net.JoinHostPort(m.Host, m.Port)
	var a smtp.Auth
	if m.User != "" {
		a = smtp.PlainAuth("", m.User, m.Password, m.Host)
	}
	msg := m.Message(caseID, category)
	if m.send != nil {
		return m.send(addr, a, m.from(), []string{m.To}, msg)
	}
	return send(addr, m.Host, m.Port == "465", a, m.from(), m.To, msg)
}

// smtpTimeout bounds the whole SMTP exchange; smtp.SendMail has none and a
// stuck server would otherwise pin a goroutine per notification forever.
const smtpTimeout = 30 * time.Second

// send delivers one message: implicit TLS on port 465, otherwise STARTTLS
// when offered. smtp.PlainAuth refuses to send credentials without TLS.
func send(addr, host string, implicitTLS bool, a smtp.Auth, from, to string, msg []byte) error {
	d := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if implicitTLS {
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(smtpTimeout))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if !implicitTLS {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
				return err
			}
		}
	}
	if a != nil {
		if err := c.Auth(a); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
