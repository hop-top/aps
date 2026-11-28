package umabridge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma"
	"hop.top/uma/companions/bot"
	"hop.top/uma/model"
)

// errInteractionDeclined marks an interaction the adapter's hook does not
// map to a message: recorded by uma, never run.
var errInteractionDeclined = errors.New("uma bridge: interaction does not map to a message")

// subscribesToInteractions reports whether the bridge asks uma for
// interaction events: only an adapter that maps them to messages gets them,
// the others keep the message subscription alone.
func (e entry) subscribesToInteractions() bool { return e.interaction != nil }

// handleInteraction runs the interaction of a turn through the same runtime
// as a message, when the adapter maps it to one.
func (b *Bridge) handleInteraction(ctx context.Context, client uma.Client, t *bot.Turn) error {
	if t.Interaction == nil || b.entry.interaction == nil {
		return nil
	}
	// A dry mapping decides before anything runs; the hook does no I/O.
	if !b.entry.interaction(t.Interaction, &msgtypes.NormalizedMessage{PlatformMetadata: map[string]any{}}) {
		return nil
	}
	return b.handle(ctx, client, t)
}

// normalizeInteraction maps the interaction of the turn in context onto an
// aps NormalizedMessage through the adapter's hook, then applies the
// service's policy as for a message.
func (p *provider) normalizeInteraction(st *turnState) (*msgtypes.NormalizedMessage, error) {
	in := st.turn.Interaction
	sender := p.entry.address(in.Actor.External.ID)
	if sender == "" {
		return nil, fmt.Errorf("uma bridge: interaction %s has no sender address", in.Ref.ID)
	}
	channel := p.entry.address(p.receiving)
	msg := &msgtypes.NormalizedMessage{
		ID:        string(in.Ref.ID),
		Timestamp: in.OccurredAt.UTC(),
		Platform:  p.platform,
		Sender:    msgtypes.Sender{ID: sender, Name: sender, PlatformHandle: sender, PlatformID: sender},
		Channel: msgtypes.Channel{
			ID: channel, Name: channel, Type: msgtypes.ChannelTypeDirect, PlatformID: channel,
		},
		PlatformMetadata: p.metadata(string(st.turn.Conversation.ID)),
	}
	msg.PlatformMetadata["uma_interaction"] = string(in.Ref.ID)
	if p.entry.interaction == nil || !p.entry.interaction(in, msg) {
		return nil, errInteractionDeclined
	}
	msg.Text = strings.TrimSpace(msg.Text)
	if err := p.agents.check(in.Actor.Kind, msg); err != nil {
		return nil, err
	}
	if p.validate != nil {
		if err := p.validate(msg); err != nil {
			return nil, err
		}
	}
	return msg, nil
}

// deliverInteraction answers an interaction turn with the action's reply: an
// ordinary message to the chat the interaction came from. uma's response in
// message mode posts that message and, for a button press, clears the
// client's progress bar afterwards, without text. When the interaction's
// response window has passed (a slow action), the reply goes as the plain
// reply it would be on a message.
func (p *provider) deliverInteraction(ctx context.Context, st *turnState, text string) (*msgtypes.DeliveryReceipt, error) {
	acc, err := st.turn.Respond(ctx, model.ResponseModeMessage, model.Audience{Visibility: model.Public}, bot.TextContent(text))
	if model.IsCode(err, model.DeadlineExpired) {
		correlation := st.turn.Event.Correlation
		if correlation.Validate() != nil {
			correlation = "aps-bridge"
		}
		inResponseTo := st.turn.Interaction.Ref
		acc, err = st.client.Messages().Reply(ctx, model.Reply{
			Command:      model.Command{Call: model.Call{Correlation: correlation}, Operation: st.turn.OperationID("reply")},
			Conversation: st.turn.Conversation,
			InResponseTo: &inResponseTo,
			Content:      bot.TextContent(text),
		})
	}
	if err != nil {
		return nil, fmt.Errorf("uma reply: %w", err)
	}
	return p.receipt(acc), nil
}

// metadata is the platform metadata every message of the service carries: the
// service, the engine that carried it and the uma conversation.
func (p *provider) metadata(conversation string) map[string]any {
	return map[string]any{
		"messenger_name":   p.service,
		"engine":           "uma",
		"uma_adapter":      p.key,
		"uma_conversation": conversation,
	}
}

// receipt is the delivery receipt of a reply uma accepted.
func (p *provider) receipt(acc model.Acceptance) *msgtypes.DeliveryReceipt {
	return &msgtypes.DeliveryReceipt{
		Provider:   p.platform,
		DeliveryID: string(acc.Operation.Ref.ID),
		Status:     "accepted",
		ProviderData: map[string]any{
			"engine":    "uma",
			"operation": string(acc.Operation.Ref.ID),
		},
	}
}
