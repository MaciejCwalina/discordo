package main

import (
	"context"
	"fmt"

	"github.com/ayn2op/arikawa/v3/gateway"
	"github.com/ayn2op/arikawa/v3/session"
	"github.com/ayn2op/arikawa/v3/state"
	"github.com/ayn2op/arikawa/v3/state/store/defaultstore"
	"github.com/ayn2op/arikawa/v3/utils/handler"
	clientgateway "github.com/ayn2op/discordo/internal/gateway"
	discohttp "github.com/ayn2op/discordo/internal/http"
)

// connect establishes a Discord gateway session with the given token.
//
// The wiring mirrors discordo's TUI client exactly: the spoofed TLS dialer
// from internal/gateway, browser-like identify properties from internal/http,
// and the same capability flags. Open blocks until READY or RESUMED arrives.
func connect(token string) (*session.Session, *state.State, error) {
	identifier := gateway.NewIdentifier(gateway.IdentifyCommand{
		Token:      token,
		Properties: discohttp.IdentifyProperties(),
		Capabilities: gateway.LazyUserNotes |
			gateway.VersionedReadStates |
			gateway.VersionedUserGuildSetttings |
			gateway.DedupeUserObjects |
			gateway.PrioritizedReadyPayload |
			gateway.MultipleGuildExperimentPopulations |
			gateway.NonChannelReadStates |
			gateway.AuthTokenRefresh |
			gateway.DebounceMessageReactions,
	})

	discordSession := session.NewWithGateway(clientgateway.New(identifier), handler.New())
	discordSession.Client = discohttp.NewClient(token)
	discordState := state.NewFromSession(discordSession, defaultstore.New())

	// READY arrives inside Open and carries the mute settings, so the
	// store must subscribe before the gateway opens.
	trackMuteSettings(discordState)

	if err := discordSession.Open(context.Background()); err != nil {
		_ = discordSession.Close()
		forgetMuteSettings(discordState)

		return nil, nil, fmt.Errorf("open gateway session: %w", err)
	}

	return discordSession, discordState, nil
}
