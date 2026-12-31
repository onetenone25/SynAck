package rendezvous

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"synack/internal/logx"
)

// DefaultServers lists CA-verified public MQTT-over-TLS brokers verified for
// direct reachability in mainland China (no proxy required) and globally.
// Used purely as zero-knowledge encrypted rendezvous mailboxes when direct IPv6
// TCP is blocked by a home router/ONT firewall. Users can override or disable
// these in Settings at any time.
var DefaultServers = []string{
	"broker.emqx.io:8883",
	"test.mosquitto.org:8886",
	"broker-cn.emqx.io:8883",
}

// SelectServers returns custom servers if configured, otherwise DefaultServers.
func SelectServers(custom []string) []string {
	var out []string
	for _, s := range custom {
		if len(s) > 0 {
			out = append(out, s)
		}
	}
	if len(out) > 0 {
		return out
	}
	return DefaultServers
}

// Options configures rendezvous signaling operations.
type Options struct {
	Servers       []string
	AllowLoopback bool // Only enabled in automated tests
	Logger        *logx.Logger
}

// SubscribeOffers connects to all configured rendezvous relays in parallel and
// subscribes to keys.TopicOffer until ctx is cancelled. For each unique, valid,
// authenticated connector offer, onOffer is invoked with a replyFn that publishes
// an encrypted listener answer back across all connected relays.
//
// Returns once at least one relay is subscribed (or all relays fail). A cleanup
// function is returned to close all relay sockets immediately.
func SubscribeOffers(
	ctx context.Context,
	keys SessionKeys,
	opts Options,
	onOffer func(offer SignalPayload, reply func(listenerEndpoints []string) error),
) (cleanup func(), err error) {
	servers := SelectServers(opts.Servers)
	logger := opts.Logger
	if logger == nil {
		logger = logx.NewNop()
	}

	subCtx, cancel := context.WithCancel(ctx)
	var (
		mu      sync.Mutex
		clients []*mqttClient
		seen    = make(map[string]struct{})
		wg      sync.WaitGroup
	)

	replyFn := func(listenerEndpoints []string) error {
		cleanEps := SanitizeEndpoints(listenerEndpoints, opts.AllowLoopback)
		if len(cleanEps) == 0 {
			return errors.New("no valid listener UDP endpoints to advertise")
		}
		env, err := SealEnvelope(keys.AEADKey, keys.TopicAnswer, SignalPayload{
			Role:      "listener",
			Endpoints: cleanEps,
		})
		if err != nil {
			return err
		}
		mu.Lock()
		snap := append([]*mqttClient(nil), clients...)
		mu.Unlock()
		sent := 0
		for _, c := range snap {
			if pubErr := c.Publish(keys.TopicAnswer, env); pubErr == nil {
				sent++
			}
		}
		if sent == 0 {
			return errors.New("failed to publish rendezvous answer to any relay")
		}
		return nil
	}

	readyCh := make(chan bool, len(servers))
	for _, srv := range servers {
		srvAddr := srv
		wg.Add(1)
		go func() {
			defer wg.Done()
			dctx, dcancel := context.WithTimeout(subCtx, 8*time.Second)
			cli, derr := dialMQTT(dctx, srvAddr)
			dcancel()
			if derr != nil {
				logger.Warn("rendezvous", logx.ErrConnectFailed, "rendezvous relay connect failed", map[string]any{
					"server": srvAddr,
					"error":  derr.Error(),
				})
				readyCh <- false
				return
			}
			sctx, scancel := context.WithTimeout(subCtx, 5*time.Second)
			serr := cli.Subscribe(sctx, keys.TopicOffer)
			scancel()
			if serr != nil {
				cli.Close()
				readyCh <- false
				return
			}

			mu.Lock()
			clients = append(clients, cli)
			mu.Unlock()
			logger.Info("rendezvous", "subscribed to encrypted rendezvous topic", map[string]any{
				"server": srvAddr,
			})
			readyCh <- true

			for {
				select {
				case <-subCtx.Done():
					cli.Close()
					return
				case <-cli.closed:
					return
				case msg := <-cli.msgCh:
					if msg.Topic != keys.TopicOffer {
						continue
					}
					payload, oerr := OpenEnvelope(keys.AEADKey, keys.TopicOffer, "connector", msg.Payload, time.Now(), opts.AllowLoopback)
					if oerr != nil {
						continue
					}
					mu.Lock()
					if _, dup := seen[payload.NonceHex]; dup {
						mu.Unlock()
						continue
					}
					seen[payload.NonceHex] = struct{}{}
					mu.Unlock()
					go onOffer(payload, replyFn)
				}
			}
		}()
	}

	// Wait until at least one relay is subscribed or all fail.
	okCount := 0
	for i := 0; i < len(servers); i++ {
		select {
		case <-subCtx.Done():
			cancel()
			wg.Wait()
			return func() {}, subCtx.Err()
		case ok := <-readyCh:
			if ok {
				okCount++
				// Return immediately as soon as the first relay is ready; others continue joining in background.
				goto subscribed
			}
		}
	}

subscribed:
	if okCount == 0 {
		cancel()
		wg.Wait()
		return func() {}, errors.New("无法连接任何加密穿透信令节点")
	}

	cleanup = func() {
		cancel()
		mu.Lock()
		for _, c := range clients {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	}
	return cleanup, nil
}

// Exchange publishes the connector's encrypted UDP endpoints to all available
// rendezvous relays and waits for the listener's authenticated encrypted answer.
// All relay connections are closed immediately once an answer arrives or ctx ends.
func Exchange(ctx context.Context, keys SessionKeys, connectorEndpoints []string, opts Options) (SignalPayload, error) {
	cleanEps := SanitizeEndpoints(connectorEndpoints, opts.AllowLoopback)
	if len(cleanEps) == 0 {
		return SignalPayload{}, errors.New("本机无可用的 UDP 打洞候选地址")
	}
	offerEnv, err := SealEnvelope(keys.AEADKey, keys.TopicOffer, SignalPayload{
		Role:      "connector",
		Endpoints: cleanEps,
	})
	if err != nil {
		return SignalPayload{}, err
	}

	servers := SelectServers(opts.Servers)
	logger := opts.Logger
	if logger == nil {
		logger = logx.NewNop()
	}

	exCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ansCh := make(chan SignalPayload, 1)
	var wg sync.WaitGroup
	var connectedMu sync.Mutex
	connected := 0

	for _, srv := range servers {
		srvAddr := srv
		wg.Add(1)
		go func() {
			defer wg.Done()
			dctx, dcancel := context.WithTimeout(exCtx, 7*time.Second)
			cli, derr := dialMQTT(dctx, srvAddr)
			dcancel()
			if derr != nil {
				logger.Warn("rendezvous", logx.ErrConnectFailed, "connector rendezvous relay connect failed", map[string]any{
					"server": srvAddr,
					"error":  derr.Error(),
				})
				return
			}
			defer cli.Close()

			sctx, scancel := context.WithTimeout(exCtx, 4*time.Second)
			if serr := cli.Subscribe(sctx, keys.TopicAnswer); serr != nil {
				scancel()
				return
			}
			scancel()

			connectedMu.Lock()
			connected++
			connectedMu.Unlock()

			// Publish offer immediately and retry periodically until answer arrives.
			_ = cli.Publish(keys.TopicOffer, offerEnv)
			ticker := time.NewTicker(1500 * time.Millisecond)
			defer ticker.Stop()

			for {
				select {
				case <-exCtx.Done():
					return
				case <-cli.closed:
					return
				case <-ticker.C:
					_ = cli.Publish(keys.TopicOffer, offerEnv)
				case msg := <-cli.msgCh:
					if msg.Topic != keys.TopicAnswer {
						continue
					}
					payload, oerr := OpenEnvelope(keys.AEADKey, keys.TopicAnswer, "listener", msg.Payload, time.Now(), opts.AllowLoopback)
					if oerr != nil {
						continue
					}
					select {
					case ansCh <- payload:
						cancel()
					default:
					}
					return
				}
			}
		}()
	}

	doneAll := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneAll)
	}()

	select {
	case ans := <-ansCh:
		cancel()
		<-doneAll
		return ans, nil
	case <-doneAll:
		connectedMu.Lock()
		c := connected
		connectedMu.Unlock()
		if c == 0 {
			return SignalPayload{}, errors.New("无法连接加密穿透信令节点，请检查网络或设置")
		}
		return SignalPayload{}, errors.New("等待对方响应光猫穿透信令超时")
	case <-ctx.Done():
		cancel()
		<-doneAll
		return SignalPayload{}, fmt.Errorf("光猫穿透信令已取消或超时: %w", ctx.Err())
	}
}
