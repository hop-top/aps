package umabridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/logging"
	"hop.top/uma/adapter"
	"hop.top/uma/adapter/mail/smtp"
	"hop.top/uma/model"
)

// extensionDeclarer is a factory that brings extension definitions.
type extensionDeclarer interface {
	Extensions() []adapter.ExtensionDefinition
}

// MailOptions are host-side settings of the mail adapters. Like Options, they
// are test seams an operator cannot set from a service.
type MailOptions struct {
	// GmailEndpoint overrides the Gmail API root, and GraphEndpoint the
	// Microsoft Graph root of a microsoft.mail service.
	GmailEndpoint string
	GraphEndpoint string
	// GoogleCertsURL overrides where the keys that sign a Pub/Sub push token
	// are fetched.
	GoogleCertsURL string
	// Poll overrides how long a mailbox receiver waits between rounds
	// (Gmail history, Graph delta, IMAP on a server without IDLE); zero takes
	// the adapter's.
	Poll time.Duration
	// Resolver answers the DNS lookups of sender evidence on an smtp.mail
	// listener; nil uses the system resolver.
	Resolver smtp.Resolver
	// Log receives the warnings of a mail adapter; nil is the global logger.
	Log *logging.Logger
}

func (o MailOptions) logger() *logging.Logger {
	if o.Log != nil {
		return o.Log
	}
	return logging.GetLogger()
}

// mailPayload is the part of the message metadata every mail adapter shares:
// imap.mail and smtp.mail keep the header fields under headers, google.mail
// and microsoft.mail at the top level.
type mailPayload struct {
	Subject           string `json:"subject"`
	InternetMessageID string `json:"internet_message_id"`
	// Recipients are the envelope recipients smtp.mail records.
	Recipients []string `json:"recipients"`
	// Mailbox, UIDValidity and UID are the position imap.mail records: the
	// server's, never the sender's.
	Mailbox     string `json:"mailbox"`
	UIDValidity uint32 `json:"uid_validity"`
	UID         uint32 `json:"uid"`
	// MailFrom is smtp.mail's envelope sender: present and empty for a
	// message with a null reverse path (a bounce).
	MailFrom *string `json:"mail_from"`
	Headers  struct {
		Subject       string `json:"subject"`
		MessageID     string `json:"message_id"`
		InReplyTo     string `json:"in_reply_to"`
		References    string `json:"references"`
		AutoSubmitted string `json:"auto_submitted"`
	} `json:"headers"`
}

func mailPayloadOf(m *model.Message) mailPayload {
	var p mailPayload
	for _, ext := range m.Metadata {
		if strings.HasSuffix(ext.Name, ".message") {
			_ = json.Unmarshal(ext.Data, &p)
		}
	}
	return p
}

// refuseAutomatedMail keeps an auto-responder and a bounce from running the
// action: answering one starts a mail loop. Automated is what RFC 3834 says:
// an Auto-Submitted value other than "no", or a null reverse path. uma
// records such mail as a message like any other; google.mail and
// microsoft.mail do not surface the header on the message, so they cannot be
// told apart here.
func refuseAutomatedMail(m *model.Message) string {
	p := mailPayloadOf(m)
	if model.IsAutoSubmitted(p.Headers.AutoSubmitted) || (p.MailFrom != nil && *p.MailFrom == "") {
		return "automated mail is not handled"
	}
	return ""
}

// mailThreadRefs reads the threading identifiers of a received message from
// the references uma normalized (email.header), falling back to the header
// fields the adapter recorded.
func mailThreadRefs(m *model.Message, p mailPayload) (own, parent string, references []string) {
	for _, ref := range m.External {
		if ref.Namespace != model.EmailHeaderNamespace {
			continue
		}
		switch ref.Kind {
		case model.RefKindEmailMessageID:
			if own == "" {
				own = ref.ID
			}
		case model.RefKindEmailInReplyTo:
			if parent == "" {
				parent = ref.ID
			}
		case model.RefKindEmailReferences:
			references = append(references, ref.ID)
		}
	}
	if own == "" && parent == "" && len(references) == 0 {
		h := model.EmailHeaders{MessageID: p.Headers.MessageID, InReplyTo: p.Headers.InReplyTo, References: p.Headers.References}
		if ids := model.ParseMsgIDs(h.MessageID); len(ids) > 0 {
			own = ids[0]
		}
		if ids := model.ParseMsgIDs(h.InReplyTo); len(ids) > 0 {
			parent = ids[0]
		}
		references = model.ParseMsgIDs(h.References)
	}
	if own == "" && p.InternetMessageID != "" {
		if ids := model.ParseMsgIDs(p.InternetMessageID); len(ids) > 0 {
			own = ids[0]
		}
	}
	return own, parent, references
}

// mailboxMessage keys a received mail the way every mail adapter does: the id is
// uma's message ref unless the adapter has a stable one (see stableMailID),
// never the Message-ID, which the sender chooses and anyone can repeat; the thread is the conversation's root Message-ID (the first of
// References, else In-Reply-To, else the message's own), and the subject and
// the threading ids ride in the metadata. The recipient of smtp.mail is the
// channel, as for http.mail.
func mailboxMessage(m *model.Message, msg *msgtypes.NormalizedMessage) {
	msg.ID = string(m.Ref.ID)
	p := mailPayloadOf(m)
	if len(p.Recipients) > 0 {
		to := p.Recipients[0]
		msg.Channel = msgtypes.Channel{ID: to, Name: to, Type: msgtypes.ChannelTypeDirect, PlatformID: to}
	}
	own, parent, references := mailThreadRefs(m, p)
	root := own
	switch {
	case len(references) > 0:
		root = references[0]
	case parent != "":
		root = parent
	}
	if root != "" {
		msg.Thread = &msgtypes.Thread{ID: root, Type: msgtypes.ThreadTypeTopic}
		msg.PlatformMetadata["message_id"] = own
		if parent != "" {
			msg.PlatformMetadata["in_reply_to"] = parent
		}
		if len(references) > 0 {
			msg.PlatformMetadata["references"] = strings.Join(references, " ")
		}
	}
	if subject := strings.TrimSpace(firstNonEmpty(p.Headers.Subject, p.Subject)); subject != "" {
		msg.PlatformMetadata["subject"] = subject
	}
	if m.Author.Assurance != "" {
		msg.PlatformMetadata["sender_assurance"] = m.Author.Assurance
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// mailServer is one server of a mail connection from the service options: the
// host, a security mode and a port, which defaults to the mode's standard one.
func mailServer(options map[string]string, hostOpt, portOpt, securityOpt, defaultSecurity string, ports [3]int) (server mailServerConfig, err error) {
	host := strings.TrimSpace(options[hostOpt])
	if host == "" {
		return server, fmt.Errorf("option %s is required", hostOpt)
	}
	security := strings.TrimSpace(options[securityOpt])
	if security == "" {
		security = defaultSecurity
	}
	port := 0
	if raw := strings.TrimSpace(options[portOpt]); raw != "" {
		n, convErr := strconv.Atoi(raw)
		if convErr != nil || n < 1 || n > 65535 {
			return server, fmt.Errorf("option %s must be a port number", portOpt)
		}
		port = n
	}
	pick := func(def int) int {
		if port != 0 {
			return port
		}
		return def
	}
	server.Host = host
	switch security {
	case core.MailSecurityTLS:
		server.TLSPort = pick(ports[0])
	case core.MailSecurityStartTLS:
		server.StartTLSPort = pick(ports[1])
	case core.MailSecurityPlain:
		// The adapter refuses plain text to any address but a loopback one.
		server.PlainPort, server.AllowPlaintextLoopback = pick(ports[2]), true
	default:
		return server, errors.New("option " + securityOpt + " must be tls, starttls or plain")
	}
	return server, nil
}

// mailServerConfig is the common shape of imap.Server and smtp.Relay.
type mailServerConfig struct {
	Host                   string
	TLSPort                int
	StartTLSPort           int
	PlainPort              int
	AllowPlaintextLoopback bool
}

// Standard ports per security mode: implicit TLS, STARTTLS, plain.
var (
	imapPorts       = [3]int{993, 143, 143}
	submissionPorts = [3]int{465, 587, 587}
)

// mailOAuth is the identity provider of an OAuth2 refresh token a service
// binds, from its options: nil when it names none.
func mailOAuth(options map[string]string) (*oauthProvider, error) {
	switch strings.TrimSpace(options[core.OptionOAuthProvider]) {
	case "":
		return nil, nil
	case core.MailOAuthGoogle:
		p := googleOAuth()
		return &p, nil
	case core.MailOAuthMicrosoft:
		p, err := microsoftOAuth(strings.TrimSpace(options[core.OptionTeamsTenantID]))
		if err != nil {
			return nil, err
		}
		return &p, nil
	}
	return nil, errors.New("option " + core.OptionOAuthProvider + " must be google or microsoft")
}

// mailPollField is the poll interval field of every uma mail adapter's
// configuration, in milliseconds.
const mailPollField = "poll_interval_ms"

// tuneMailPoll sets the poll interval a mail adapter's configuration carries,
// for a host that overrides it (a test).
func tuneMailPoll(ext model.Extension, o Options) (model.Extension, error) {
	if o.Mail.Poll <= 0 {
		return ext, nil
	}
	var cfg map[string]any
	if err := json.Unmarshal(ext.Data, &cfg); err != nil {
		return ext, fmt.Errorf("mail configuration: %w", err)
	}
	cfg[mailPollField] = o.Mail.Poll.Milliseconds()
	data, err := json.Marshal(cfg)
	if err != nil {
		return ext, fmt.Errorf("mail configuration: %w", err)
	}
	ext.Data = data
	return ext, nil
}

// providerMessageID is the id the provider gave the message: Gmail's, Graph's.
// The sender has no say in it. imap.mail reports the Message-ID there, which
// is why it is not read for IMAP.
func providerMessageID(m *model.Message) string {
	for _, ref := range m.External {
		if ref.Namespace == model.ProviderMessageNamespace && ref.Kind == model.RefKindMessage && ref.ID != "" {
			return ref.ID
		}
	}
	return ""
}

// stableMailMessage is mailboxMessage with an id that outlives the process. A
// mailbox receiver reads the last hour again at every start, and uma's own ids
// are new each time; the reply history is keyed by this id, so a message
// already answered is not run again. The id is what the provider assigned:
// the Gmail or Graph message id, or the IMAP mailbox position, which is the
// server's.
func stableMailMessage(prefix string) func(*model.Message, *msgtypes.NormalizedMessage) {
	return func(m *model.Message, msg *msgtypes.NormalizedMessage) {
		mailboxMessage(m, msg)
		var id string
		if prefix == "imap" {
			p := mailPayloadOf(m)
			if p.UID != 0 {
				id = fmt.Sprintf("%s:%d:%d", p.Mailbox, p.UIDValidity, p.UID)
			}
		} else {
			id = providerMessageID(m)
		}
		if id != "" {
			msg.ID = prefix + ":" + id
		}
	}
}
