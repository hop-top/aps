package service

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"

	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/msgroute"
)

func newAddCmd() *cobra.Command {
	opts := addOptions{}

	cmd := &cobra.Command{
		Use:   "add <service-id> --type <type-or-adapter-alias> --profile <profile-id>",
		Short: "Add a profile-facing service",
		Long: `Add a profile-facing service.

The --type flag accepts canonical service types and adapter aliases. Adapter
aliases are resolved through kit aliasing before APS persists the service.

--type uma opts a message service into provider I/O hosted by an in-process
uma engine instead of the aps-native provider; pick the provider with
--uma-adapter. A flag the uma bridge ignores (--template-name, for one) is
accepted and warned about on stderr, once per flag; the service is still added.
--format json, --format yaml and --quiet silence the warning.

--format json or --format yaml prints one document for the added service
instead of the key: value lines.

--dry-run resolves the type, validates the config and prints the plan (the
resolved type and adapter, the effect on the service store, config issues
and warnings) without saving anything. An existing id without --force fails as a real run
does; config issues are reported as warnings and do not fail the preview.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.profile, _ = cmd.Flags().GetString("profile")
			return runAdd(cmd, args[0], opts)
		},
	}

	cmd.Flags().StringVar(&opts.typeInput, "type", "", "Service type or adapter alias")
	cmd.Flags().StringVar(&opts.adapter, "adapter", "", "Concrete adapter when --type is canonical")
	cmd.Flags().StringArrayVar(&opts.env, "env", nil, "Environment binding KEY=VALUE, repeatable; VALUE may be a literal or secret:NAME to resolve NAME from the profile secret store, then the environment")
	cmd.Flags().StringArrayVar(&opts.labels, "label", nil, "Metadata label KEY=VALUE, repeatable")
	cmd.Flags().StringVar(&opts.description, "description", "", "Human-readable description")
	cmd.Flags().StringVar(&opts.site, "site", "", "Ticket adapter site or base URL")
	cmd.Flags().StringVar(&opts.project, "project", "", "Ticket adapter project key, ID, or path")
	cmd.Flags().StringVar(&opts.jql, "jql", "", "Jira issue query")
	cmd.Flags().StringVar(&opts.workspace, "linear-workspace", "", "Linear workspace key or ID")
	cmd.Flags().StringVar(&opts.team, "team", "", "Linear team key or ID")
	cmd.Flags().StringVar(&opts.group, "group", "", "GitLab group path or ID")
	cmd.Flags().StringVar(&opts.events, "events", "", "Comma-separated ticket events to receive")
	cmd.Flags().StringVar(&opts.receive, "receive", "", "Message receive mode: polling or webhook")
	cmd.Flags().StringVar(&opts.provider, "provider", "", "Message provider, such as twilio or whatsapp-cloud")
	cmd.Flags().StringVar(&opts.umaAdapter, "uma-adapter", "", "uma service adapter: "+strings.Join(core.UmaAdapterCatalogue(), ", "))
	cmd.Flags().StringVar(&opts.from, "from", "", "Sender phone number or provider identity")
	cmd.Flags().StringVar(&opts.webhookURL, "webhook-url", "", "Public provider webhook URL used for signature validation")
	cmd.Flags().StringVar(&opts.phoneNumberID, "phone-number-id", "", "WhatsApp phone number ID")
	cmd.Flags().StringVar(&opts.verifyToken, "verify-token", "", "WhatsApp Cloud webhook verification token")
	cmd.Flags().StringVar(&opts.verifyTokenEnv, "verify-token-env", "", "Environment variable holding WhatsApp Cloud verification token")
	cmd.Flags().StringArrayVar(&opts.allowedChannels, "allowed-channel", nil, "Allowed message channel ID, repeatable")
	cmd.Flags().StringArrayVar(&opts.allowedGuilds, "allowed-guild", nil, "Allowed Discord guild ID, repeatable")
	cmd.Flags().StringArrayVar(&opts.allowedChats, "allowed-chat", nil, "Allowed chat ID, repeatable")
	cmd.Flags().StringArrayVar(&opts.allowedNumbers, "allowed-number", nil, "Allowed phone number, repeatable")
	cmd.Flags().StringArrayVar(&opts.allowedSenders, "allowed-sender", nil, "Allowed email sender: exact address or *@domain glob (case-insensitive), repeatable")
	cmd.Flags().StringVar(&opts.signingSecretEnv, "signing-secret-env", "", "WhatsApp provider signing secret environment variable (provider-native signature; for generic webhook auth use --signature-secret-env)")
	cmd.Flags().StringVar(&opts.authScheme, "auth-scheme", "", "Generic webhook auth scheme: "+strings.Join(core.AuthSchemes, ", ")+" (bearer/token read --auth-token-env; hmac-sha256/ed25519 read --signature-secret-env)")
	cmd.Flags().StringVar(&opts.authTokenEnv, "auth-token-env", "", "Environment variable holding the generic webhook bearer/token secret")
	cmd.Flags().StringVar(&opts.signatureSecretEnv, "signature-secret-env", "", "Environment variable holding the generic webhook HMAC secret or Ed25519 public key")
	cmd.Flags().StringArrayVar(&opts.options, "option", nil, "Raw service option KEY=VALUE, repeatable; escape hatch for options without a flag (named flags win on the same key)")
	cmd.Flags().StringVar(&opts.templateName, "template-name", "", "WhatsApp template name for business-initiated replies")
	cmd.Flags().StringVar(&opts.languageCode, "language-code", "", "WhatsApp template language code")
	cmd.Flags().BoolVar(&opts.templateRequired, "template-required", false, "Require WhatsApp outbound delivery to use a template")
	cmd.Flags().StringVar(&opts.botUserID, "bot-user-id", "", "Slack bot user ID used for mention-only routing")
	cmd.Flags().BoolVar(&opts.requireBotMention, "require-bot-mention", false, "Require Slack channel messages to mention the bot")
	cmd.Flags().StringVar(&opts.defaultAction, "default-action", "", "Default profile action for routed messages or tickets")
	cmd.Flags().StringVar(&opts.routeTable, "route-table", "", "Sender route table YAML for message services (replaces --default-action; relative paths resolve against the services directory)")
	cmd.Flags().StringVar(&opts.contacts, "contacts", "", "Contacts snapshot YAML consulted by --route-table (org:/contact: selectors)")
	cmd.Flags().StringVar(&opts.reply, "reply", "", "Reply behavior: text, comment, status, auto, or none")
	cmd.Flags().IntVar(&opts.historyTurns, "history-turns", 0, "Prior conversation turns attached to each routed action run (0 = default 20)")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Overwrite an existing service with the same ID")

	// --dry-run and --profile are inherited from the persistent
	// globals (kit/cli auto-registers --dry-run; --profile is in
	// root.go Globals). Reading happens in RunE.

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)

	cmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		_, _ = fmt.Fprint(cmd.OutOrStdout(), cmd.UsageString())
		typeInput, _ := cmd.Flags().GetString("type")
		adapterInput, _ := cmd.Flags().GetString("adapter")
		if strings.TrimSpace(typeInput) == "" {
			return
		}
		resolved, err := core.ResolveServiceType(typeInput, adapterInput)
		if err != nil {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\nResolution error: %v\n", err)
			return
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(),
			"\nResolved:\n  input_type: %s\n  type: %s\n  adapter: %s\n",
			resolved.InputType, resolved.Type, resolved.Adapter)
	})

	return cmd
}

type addOptions struct {
	typeInput          string
	adapter            string
	profile            string
	env                []string
	labels             []string
	description        string
	site               string
	project            string
	jql                string
	workspace          string
	team               string
	group              string
	events             string
	receive            string
	provider           string
	umaAdapter         string
	from               string
	webhookURL         string
	phoneNumberID      string
	verifyToken        string
	verifyTokenEnv     string
	allowedChannels    []string
	allowedGuilds      []string
	allowedChats       []string
	allowedNumbers     []string
	allowedSenders     []string
	signingSecretEnv   string
	authScheme         string
	authTokenEnv       string
	signatureSecretEnv string
	options            []string
	templateName       string
	languageCode       string
	templateRequired   bool
	botUserID          string
	requireBotMention  bool
	defaultAction      string
	routeTable         string
	contacts           string
	reply              string
	historyTurns       int
	force              bool
}

func runAdd(cmd *cobra.Command, id string, opts addOptions) error {
	resolved, err := core.ResolveServiceType(opts.typeInput, opts.adapter)
	if err != nil {
		// An alias of a retired adapter no longer resolves; say why.
		for _, serviceType := range []string{core.ServiceTypeMessage, core.ServiceTypeTicket} {
			if refusal, retired := core.RetiredServiceAddRefusal(&core.ServiceConfig{Type: serviceType, Adapter: opts.typeInput}); retired {
				return errors.New(refusal)
			}
		}
		return err
	}
	if refusal, retired := core.RetiredServiceAddRefusal(&core.ServiceConfig{Type: resolved.Type, Adapter: resolved.Adapter}); retired {
		return errors.New(refusal)
	}
	if strings.TrimSpace(opts.profile) == "" {
		return fmt.Errorf("--profile is required")
	}

	env, err := parseKeyValues(opts.env, "--env")
	if err != nil {
		return err
	}
	labels, err := parseKeyValues(opts.labels, "--label")
	if err != nil {
		return err
	}

	routing, err := serviceRouting(opts)
	if err != nil {
		return err
	}
	rawOptions, err := parseKeyValues(opts.options, "--option")
	if err != nil {
		return err
	}

	service := &core.ServiceConfig{
		ID:          id,
		Type:        resolved.Type,
		Adapter:     resolved.Adapter,
		Profile:     opts.profile,
		Description: opts.description,
		Env:         env,
		Labels:      labels,
		Options:     serviceOptions(opts, rawOptions),
		Routing:     routing,
	}

	noteNativeTransport(service)
	validation := core.ValidateServiceConfig(service)
	warnIgnoredUmaOptions(cmd, service)
	if kitcli.IsDryRun(cmd) {
		return previewAdd(cmd, id, opts, resolved, service, validation)
	}
	format := structuredFormat()
	var doc *addDoc
	if format != "" {
		doc = &addDoc{
			ID: service.ID, InputType: resolved.InputType, Type: resolved.Type,
			Adapter: resolved.Adapter, Profile: service.Profile,
			validationDoc: newValidationDoc(validation),
		}
		if resolved.Aliased {
			doc.ResolvedBy = "kit alias"
		}
	} else {
		printResolved(cmd, resolved)
		renderValidation(cmd, validation)
	}
	if err := refuseExisting(id, opts.force); err != nil {
		return err
	}
	// Validate the in-memory config before anything touches disk: an
	// invalid record must never be persisted (it would mount a webhook
	// route for a service that cannot dispatch).
	if !validation.Valid {
		if doc != nil {
			if err := emitDoc(cmd, format, doc); err != nil {
				return err
			}
		}
		return fmt.Errorf("service config is invalid")
	}

	replacing, _ := core.ServiceExists(id)
	if err := core.SaveService(service); err != nil {
		return err
	}
	path, err := core.GetServicePath(id)
	if err != nil {
		return err
	}
	if doc != nil {
		doc.Saved = path
		if service.Adapter == core.AdapterUma {
			doc.Note = historyNote(id, replacing)
		}
		return emitDoc(cmd, format, doc)
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "saved: %s\n", path)
	if service.Adapter == core.AdapterUma {
		printHistoryNote(cmd, id, replacing)
	}
	return nil
}

// warnIgnoredUmaOptions writes one line to stderr for each option set on a uma
// service that the uma bridge does not read, naming the flag the operator
// passed. The service is added regardless: this is a warning, not a refusal.
// Machine-readable output (--format json or yaml) and --quiet keep stderr
// clean, so a script that parses the command never sees it.
func warnIgnoredUmaOptions(cmd *cobra.Command, service *core.ServiceConfig) {
	if globals.Quiet() || machineReadableFormat(globals.Format()) {
		return
	}
	for _, ignored := range core.UmaIgnoredOptions(service) {
		label := "--option " + ignored.Option
		switch {
		case ignored.Default:
			// Unset, so its default is what has no effect.
			label = "the default --" + ignored.Flag + " " + ignored.Value
		case ignored.Flag != "" && cmd.Flags().Changed(ignored.Flag):
			label = "--" + ignored.Flag
		}
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s has no effect on a uma service: %s\n", label, ignored.Advice)
	}
}

// machineReadableFormat reports whether --format asks for output a program
// parses.
func machineReadableFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json", "yaml":
		return true
	}
	return false
}

// historyNote is what keeps conversation history across a conversion:
// history is keyed by the service id, uma or native alike.
func historyNote(id string, replacing bool) string {
	if replacing {
		return fmt.Sprintf("replacing existing service %s; its conversation history continues under the same id", id)
	}
	return "conversation history is keyed by the service id; to keep the history of a native service " +
		"you convert, add the uma service under its id with --force"
}

// printHistoryNote writes historyNote as a note line.
func printHistoryNote(cmd *cobra.Command, id string, replacing bool) {
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "note: %s\n", historyNote(id, replacing))
}

// refuseExisting rejects re-adding an existing service ID unless --force
// was given; add has no update/remove verbs, so silent overwrite would be
// the only way to lose a working config.
func refuseExisting(id string, force bool) error {
	exists, err := core.ServiceExists(id)
	if err != nil {
		return fmt.Errorf("check existing service: %w", err)
	}
	if exists && !force {
		return fmt.Errorf("service %q already exists; pass --force to overwrite it", id)
	}
	return nil
}

// serviceOptions assembles the option map: --option KEY=VALUE entries seed
// it, then named flags overwrite the same keys so the documented flag is
// always the one that wins.
func serviceOptions(opts addOptions, raw map[string]string) map[string]string {
	options := map[string]string{}
	for key, value := range raw {
		addOption(options, key, value)
	}
	addOption(options, "site", opts.site)
	addOption(options, "project", opts.project)
	addOption(options, "jql", opts.jql)
	addOption(options, "workspace", opts.workspace)
	addOption(options, "team", opts.team)
	addOption(options, "group", opts.group)
	addOption(options, "events", opts.events)
	addOption(options, "receive", opts.receive)
	addOption(options, "provider", opts.provider)
	addOption(options, core.OptionUmaAdapter, opts.umaAdapter)
	addOption(options, "from", opts.from)
	addOption(options, "webhook_url", opts.webhookURL)
	addOption(options, "phone_number_id", opts.phoneNumberID)
	addOption(options, "verify_token", opts.verifyToken)
	addOption(options, "verify_token_env", opts.verifyTokenEnv)
	addOption(options, "allowed_channels", joinValues(opts.allowedChannels))
	addOption(options, "allowed_guilds", joinValues(opts.allowedGuilds))
	addOption(options, "allowed_chats", joinValues(opts.allowedChats))
	addOption(options, "allowed_numbers", joinValues(opts.allowedNumbers))
	addOption(options, core.OptionAllowedSenders, joinValues(opts.allowedSenders))
	addOption(options, "signing_secret_env", opts.signingSecretEnv)
	addOption(options, core.OptionAuthScheme, opts.authScheme)
	addOption(options, core.OptionAuthTokenEnv, opts.authTokenEnv)
	addOption(options, core.OptionSignatureSecretEnv, opts.signatureSecretEnv)
	addOption(options, "template_name", opts.templateName)
	addOption(options, "language_code", opts.languageCode)
	if opts.templateRequired {
		addOption(options, "template_required", "true")
	}
	addOption(options, "bot_user_id", opts.botUserID)
	if opts.requireBotMention {
		addOption(options, "require_bot_mention", "true")
	}
	addOption(options, "default_action", opts.defaultAction)
	addOption(options, "reply", opts.reply)
	if opts.historyTurns > 0 {
		addOption(options, "history_turns", strconv.Itoa(opts.historyTurns))
	}
	if len(options) == 0 {
		return nil
	}
	return options
}

// serviceRouting builds the routing block from --route-table/--contacts.
// Both files are referenced, not copied; the table is compiled at
// validation and at every inbound message.
func serviceRouting(opts addOptions) (*msgroute.Config, error) {
	table := strings.TrimSpace(opts.routeTable)
	contacts := strings.TrimSpace(opts.contacts)
	if table == "" {
		if contacts != "" {
			return nil, fmt.Errorf("--contacts requires --route-table")
		}
		return nil, nil
	}
	routing := &msgroute.Config{File: table}
	if contacts != "" {
		routing.Contacts = &msgroute.ContactsConfig{Path: contacts}
	}
	return routing, nil
}

func joinValues(values []string) string {
	clean := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			clean = append(clean, value)
		}
	}
	return strings.Join(clean, ",")
}

func addOption(options map[string]string, key, value string) {
	value = strings.TrimSpace(value)
	if value != "" {
		options[key] = value
	}
}

func printResolved(cmd *cobra.Command, resolved core.ResolvedServiceType) {
	_, _ = fmt.Fprintf(cmd.OutOrStdout(),
		"input_type: %s\ntype: %s\nadapter: %s\n",
		resolved.InputType, resolved.Type, resolved.Adapter)
	if resolved.Aliased {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "resolved_by: kit alias")
	}
}

func parseKeyValues(values []string, flagName string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for _, value := range values {
		key, val, ok := strings.Cut(value, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("%s must be KEY=VALUE, got %q", flagName, value)
		}
		out[strings.TrimSpace(key)] = val
	}
	return out, nil
}

// previewAdd renders the plan for a dry run: what a real run would
// resolve and save, and the config problems it would stop on. Nothing is
// written.
func previewAdd(cmd *cobra.Command, id string, opts addOptions, resolved core.ResolvedServiceType, service *core.ServiceConfig, validation core.ServiceValidationResult) error {
	exists, _ := core.ServiceExists(id)
	if exists && !opts.force {
		return refuseExisting(id, opts.force)
	}
	args := map[string]any{
		"id":         id,
		"input_type": resolved.InputType,
		"type":       resolved.Type,
		"adapter":    resolved.Adapter,
		"profile":    service.Profile,
		"force":      opts.force,
	}
	if resolved.Aliased {
		args["resolved_by"] = "kit alias"
	}
	plan := kitcli.Plan{Args: args, PrerequisitesChecked: []string{"type resolved"}}
	if validation.Valid {
		plan.PrerequisitesChecked = append(plan.PrerequisitesChecked, "config valid")
		kind, detail := "create", "undo with: remove the service file"
		if exists {
			kind, detail = "update", "--force replaces the existing service"
		}
		plan.Effects = []kitcli.Effect{dryrun.Effect(kind, "service:"+id, !exists, detail)}
	}
	for _, issue := range validation.Issues {
		plan.Warnings = append(plan.Warnings, "invalid: "+issue)
	}
	plan.Warnings = append(plan.Warnings, validation.Warnings...)
	if !validation.Valid {
		plan.Warnings = append(plan.Warnings, "service config is invalid: a real run saves nothing and fails")
	}
	_, err := dryrun.PreviewWith(cmd, plan)
	return dryrun.Wrap(err)
}
