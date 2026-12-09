package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/ayn2op/arikawa/v3/session"
)

const (
	reconnectPollInterval   = 5 * time.Second
	reconnectInitialBackoff = 1 * time.Second
	reconnectMaxBackoff     = 30 * time.Second
)

// startReconnectWatchdog polls the session every five seconds and, whenever
// the gateway is dead, attempts recovery by calling session.Open in a
// background goroutine. Successful recovery clears the status label and
// resets the backoff; failures apply exponential backoff starting at one
// second, doubling up to thirty seconds. It exits when stop is closed.
func startReconnectWatchdog(getSession func() *session.Session, setStatus func(string), logger *log.Logger, stop <-chan struct{}) {
	go func() {
		backoff := reconnectInitialBackoff

		pollTicker := time.NewTicker(reconnectPollInterval)
		defer pollTicker.Stop()

		for {
			select {
			case <-stop:
				return
			case <-pollTicker.C:
			}

			currentSession := getSession()
			if currentSession == nil || currentSession.GatewayIsAlive() {
				continue
			}

			logger.Printf("gateway is not alive, attempting to reconnect")
			setStatus("reconnecting...")

			openResult := make(chan error, 1)
			go func() {
				openResult <- currentSession.Open(context.Background())
			}()

			var openErr error
			select {
			case <-stop:
				return
			case openErr = <-openResult:
			}

			if openErr != nil {
				logger.Printf("reconnect attempt failed: %v, retrying in %s", openErr, backoff)
				setStatus(fmt.Sprintf("reconnecting... retry in %s", backoff))

				backoffTimer := time.NewTimer(backoff)
				select {
				case <-stop:
					backoffTimer.Stop()
					return
				case <-backoffTimer.C:
				}

				backoff *= 2
				if backoff > reconnectMaxBackoff {
					backoff = reconnectMaxBackoff
				}
				continue
			}

			logger.Printf("gateway reconnected")
			setStatus("")
			backoff = reconnectInitialBackoff
		}
	}()
}
