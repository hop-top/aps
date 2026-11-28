package core

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Options and bindings of the poll interval and the push notifications of
// google.mail and microsoft.mail. They carry the names of the uma adapters'
// own configuration fields.
const (
	// OptionMailPollIntervalMS is the wait between two reads of the mailbox
	// (Gmail history, Graph delta), in milliseconds. Polling stays on next to
	// push as the safety net.
	OptionMailPollIntervalMS = "poll_interval_ms"
	// OptionMailTopic is the Cloud Pub/Sub topic users.watch publishes to,
	// projects/<project>/topics/<topic>. Setting it turns Gmail push on, with
	// OptionMailPushAudience and OptionMailPushServiceAccount, which the
	// push subscription's OIDC token must carry.
	OptionMailTopic              = "topic"
	OptionMailPushAudience       = "push_audience"
	OptionMailPushServiceAccount = "push_service_account"
	// OptionMailNotificationURL is the public https URL Graph posts change
	// notifications to: the service's own webhook URL. Setting it turns Graph
	// push on, with the secret bound to EnvMicrosoftNotificationSecret, from
	// which the subscription's clientState is derived.
	OptionMailNotificationURL      = "notification_url"
	EnvMicrosoftNotificationSecret = "MICROSOFT_NOTIFICATION_SECRET"
)

// Bounds of the mail poll interval. The default, five minutes, is the
// adapters'.
const (
	MailPollMin     = 30 * time.Second
	MailPollMax     = time.Hour
	MailPollDefault = 5 * time.Minute

	// MinNotificationSecretBytes is the shortest notification secret the
	// bridge accepts: the client state is derived from it.
	MinNotificationSecretBytes = 16
)

// mailNotificationScheme is the only scheme Graph posts notifications to.
const mailNotificationScheme = "https"

// gmailTopic is a Cloud Pub/Sub topic resource name, as the adapter checks it.
var gmailTopic = regexp.MustCompile(`^projects/[a-z][a-z0-9.:-]{4,61}[a-z0-9]/topics/[A-Za-z][A-Za-z0-9._~+%-]{2,254}$`)

// MailPollInterval reads option poll_interval_ms: zero when unset (the
// adapter's default applies), else the interval within its bounds.
func MailPollInterval(options map[string]string) (time.Duration, error) {
	raw := strings.TrimSpace(options[OptionMailPollIntervalMS])
	if raw == "" {
		return 0, nil
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, mailPollError()
	}
	d := time.Duration(ms) * time.Millisecond
	if ms < 0 || d < MailPollMin || d > MailPollMax {
		return 0, mailPollError()
	}
	return d, nil
}

func mailPollError() error {
	return fmt.Errorf("option %s must be a whole number of milliseconds from %d (30s) to %d (1h)",
		OptionMailPollIntervalMS, MailPollMin.Milliseconds(), MailPollMax.Milliseconds())
}

func validateMailPoll(key string, options map[string]string, result *ServiceValidationResult) {
	if _, err := MailPollInterval(options); err != nil {
		result.Issues = append(result.Issues, "uma "+key+" "+err.Error())
	}
}

// GmailPushEnabled reports whether a google.mail service takes Pub/Sub push
// notifications: it names a topic.
func GmailPushEnabled(options map[string]string) bool {
	return strings.TrimSpace(options[OptionMailTopic]) != ""
}

// GraphPushEnabled reports whether a microsoft.mail service takes Graph change
// notifications: it names the public notification URL.
func GraphPushEnabled(options map[string]string) bool {
	return strings.TrimSpace(options[OptionMailNotificationURL]) != ""
}

func validateGmailPush(options map[string]string, result *ServiceValidationResult) {
	const key = UmaAdapterGoogleMail
	topic := strings.TrimSpace(options[OptionMailTopic])
	audience := strings.TrimSpace(options[OptionMailPushAudience])
	account := strings.TrimSpace(options[OptionMailPushServiceAccount])
	if topic == "" {
		if audience != "" || account != "" {
			result.Issues = append(result.Issues, "uma "+key+" options "+OptionMailPushAudience+" and "+
				OptionMailPushServiceAccount+" need option "+OptionMailTopic+" (projects/<project>/topics/<topic>)")
		}
		return
	}
	if !gmailTopic.MatchString(topic) {
		result.Issues = append(result.Issues, "uma "+key+" option "+OptionMailTopic+" must be projects/<project>/topics/<topic>")
	}
	if audience == "" || len(audience) > 2048 || strings.ContainsFunc(audience, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		result.Issues = append(result.Issues, "uma "+key+" with option "+OptionMailTopic+" requires option "+OptionMailPushAudience+
			" (the audience the push subscription's OIDC token carries, normally the service webhook URL)")
	}
	if _, ok := bareAddress(account); !ok {
		result.Issues = append(result.Issues, "uma "+key+" with option "+OptionMailTopic+" requires option "+OptionMailPushServiceAccount+
			" (the email of the service account the push subscription authenticates as)")
	}
}

func validateGraphPush(service *ServiceConfig, result *ServiceValidationResult) {
	const key = UmaAdapterMicrosoftMail
	raw := strings.TrimSpace(service.Options[OptionMailNotificationURL])
	if raw == "" {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != mailNotificationScheme || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		result.Issues = append(result.Issues, "uma "+key+" option "+OptionMailNotificationURL+
			" must be the public https URL of the service webhook, without credentials, query or fragment")
	} else if want := ServiceWebhookPath(service); !strings.HasSuffix(strings.TrimRight(u.Path, "/"), want) {
		result.Warnings = append(result.Warnings, "uma "+key+" option "+OptionMailNotificationURL+
			" does not end in this service's webhook route "+want+"; Graph's notifications reach it only if a proxy maps that URL to the route")
	}
	requireEnv(service.Env, result, EnvMicrosoftNotificationSecret)
}
