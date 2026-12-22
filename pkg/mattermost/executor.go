package mattermost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/elvinyao/go-service-platform/pkg/executor"
	"github.com/elvinyao/go-service-platform/pkg/ruleengine"
)

// Executor types registered by this package.
const (
	PostExecutorType     = "mattermost_post"
	ReactionExecutorType = "mattermost_reaction"
)

// PostExecutor posts a message as the bot.
//
// Params:
//
//	template    message text, rendered with executor.RenderTemplate (required)
//	channel_id  where to post; defaults to the event's payload.channel.id
//	thread      true to reply in the thread of the triggering post
//
// Retries are safe: each post carries a pending_post_id derived from the event
// ID, action ID, channel, thread and text, so Mattermost returns the first post
// instead of posting again.
type PostExecutor struct {
	client *Client
}

// NewPostExecutor returns a PostExecutor that posts through client.
func NewPostExecutor(client *Client) *PostExecutor {
	return &PostExecutor{client: client}
}

// Type returns "mattermost_post".
func (e *PostExecutor) Type() string { return PostExecutorType }

// ValidateAction checks the parameters at startup: a template that parses,
// and channel_id and thread of the right types when given.
func (e *PostExecutor) ValidateAction(action ruleengine.Action) error {
	tmpl, _ := action.Params["template"].(string)
	if tmpl == "" {
		return errors.New("mattermost_post requires params.template")
	}
	if err := executor.ParseTemplate(tmpl); err != nil {
		return fmt.Errorf("mattermost_post template: %w", err)
	}
	if err := optionalParam[string](action, "channel_id"); err != nil {
		return err
	}
	return optionalParam[bool](action, "thread")
}

// Execute renders the template and creates the post.
func (e *PostExecutor) Execute(ctx context.Context, message ruleengine.Message, action ruleengine.Action) error {
	tmpl, _ := action.Params["template"].(string)
	if tmpl == "" {
		return executor.Permanent(errors.New("mattermost_post requires params.template"))
	}
	text, err := executor.RenderTemplate(tmpl, message)
	if err != nil {
		return executor.Permanent(fmt.Errorf("render mattermost_post template: %w", err))
	}

	channelID, _ := action.Params["channel_id"].(string)
	if channelID == "" {
		channelID = payloadString(message, "payload.channel.id")
	}
	if channelID == "" {
		return executor.Permanent(errors.New("mattermost_post needs params.channel_id or an event with payload.channel.id"))
	}

	post := Post{ChannelID: channelID, Message: text}
	if thread, _ := action.Params["thread"].(bool); thread {
		rootID, err := e.threadRoot(ctx, message)
		if err != nil {
			return err
		}
		post.RootID = rootID
	}
	post.PendingPostID = pendingPostID(message.ID, action.ID, post)
	_, err = e.client.CreatePost(ctx, post)
	return err
}

// threadRoot returns the root post of the thread the event belongs to. Post
// events carry it; for a reaction, the reacted-to post is looked up.
func (e *PostExecutor) threadRoot(ctx context.Context, message ruleengine.Message) (string, error) {
	if threadID := payloadString(message, "payload.post.thread_id"); threadID != "" {
		return threadID, nil
	}
	postID := payloadString(message, "payload.post.id")
	if postID == "" {
		return "", executor.Permanent(errors.New("mattermost_post thread reply needs an event with payload.post.id"))
	}
	post, err := e.client.GetPost(ctx, postID)
	if err != nil {
		return "", err
	}
	if post.RootID != "" {
		return post.RootID, nil
	}
	return post.ID, nil
}

// ReactionExecutor adds an emoji reaction as the bot.
//
// Params:
//
//	emoji    emoji name such as "white_check_mark" (required)
//	post_id  post to react to; defaults to the event's payload.post.id
type ReactionExecutor struct {
	client *Client
}

// NewReactionExecutor returns a ReactionExecutor that reacts through client.
func NewReactionExecutor(client *Client) *ReactionExecutor {
	return &ReactionExecutor{client: client}
}

// Type returns "mattermost_reaction".
func (e *ReactionExecutor) Type() string { return ReactionExecutorType }

// ValidateAction checks the parameters at startup: emoji is required, and
// post_id must be a string when given.
func (e *ReactionExecutor) ValidateAction(action ruleengine.Action) error {
	if emoji, _ := action.Params["emoji"].(string); emoji == "" {
		return errors.New("mattermost_reaction requires params.emoji")
	}
	return optionalParam[string](action, "post_id")
}

// Execute adds the reaction.
func (e *ReactionExecutor) Execute(ctx context.Context, message ruleengine.Message, action ruleengine.Action) error {
	emoji, _ := action.Params["emoji"].(string)
	if emoji == "" {
		return executor.Permanent(errors.New("mattermost_reaction requires params.emoji"))
	}
	postID, _ := action.Params["post_id"].(string)
	if postID == "" {
		postID = payloadString(message, "payload.post.id")
	}
	if postID == "" {
		return executor.Permanent(errors.New("mattermost_reaction needs params.post_id or an event with payload.post.id"))
	}
	return e.client.AddReaction(ctx, postID, emoji)
}

// optionalParam reports an error when params[name] is present but not a T.
func optionalParam[T any](action ruleengine.Action, name string) error {
	value, ok := action.Params[name]
	if !ok {
		return nil
	}
	if _, ok := value.(T); !ok {
		var zero T
		return fmt.Errorf("%s params.%s must be a %T, got %T", action.Executor, name, zero, value)
	}
	return nil
}

func payloadString(message ruleengine.Message, path string) string {
	value, ok := message.Field(path)
	if !ok {
		return ""
	}
	text, _ := value.(string)
	return text
}

// pendingPostID is stable for one action on one event, so retries of that
// action are recognized by Mattermost as the same post. The post is included
// because action IDs are optional: two different posts for one event must not
// be mistaken for a retry, or Mattermost would silently drop the second.
func pendingPostID(messageID, actionID string, post Post) string {
	if messageID == "" {
		return ""
	}
	parts := []string{messageID, actionID, post.ChannelID, post.RootID, post.Message}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "gsp-" + hex.EncodeToString(sum[:16])
}
