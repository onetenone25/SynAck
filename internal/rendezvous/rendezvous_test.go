package rendezvous

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

func TestEnvelopeSealOpenAndSecurityGuards(t *testing.T) {
	var tid, nonce [16]byte
	for i := range tid {
		tid[i] = byte(i + 1)
		nonce[i] = byte(100 + i)
	}
	pubKey := make([]byte, 32)
	pubKey[0] = 0xAA
	keys := DeriveSessionKeys(tid, nonce, pubKey)

	if keys.TopicOffer == keys.TopicAnswer {
		t.Fatal("offer and answer topics must differ")
	}

	raw, err := SealEnvelope(keys.AEADKey, keys.TopicOffer, SignalPayload{
		Role:      "connector",
		Endpoints: []string{"[240e:40c:f01:1::2]:49152", "0.0.0.0:1234", "224.0.0.1:1234", "127.0.0.1:9999"},
	})
	if err != nil {
		t.Fatalf("SealEnvelope failed: %v", err)
	}
	// Plaintext IP must never appear inside ciphertext.
	if bytes.Contains(raw, []byte("240e:40c")) {
		t.Fatal("ciphertext leaked plaintext IPv6 address")
	}

	// Valid decrypt filters unsafe/loopback endpoints when allowLoopback=false.
	opened, err := OpenEnvelope(keys.AEADKey, keys.TopicOffer, "connector", raw, time.Now(), false)
	if err != nil {
		t.Fatalf("OpenEnvelope failed: %v", err)
	}
	if len(opened.Endpoints) != 1 || opened.Endpoints[0] != "[240e:40c:f01:1::2]:49152" {
		t.Fatalf("unexpected sanitized endpoints: %v", opened.Endpoints)
	}

	// Wrong role must fail AAD check.
	if _, err := OpenEnvelope(keys.AEADKey, keys.TopicOffer, "listener", raw, time.Now(), false); err == nil {
		t.Fatal("expected role mismatch to fail authentication")
	}

	// Tampered ciphertext must fail GCM check.
	tampered := append([]byte(nil), raw...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := OpenEnvelope(keys.AEADKey, keys.TopicOffer, "connector", tampered, time.Now(), false); err == nil {
		t.Fatal("expected tampered envelope to fail")
	}

	// Expired timestamp must fail.
	if _, err := OpenEnvelope(keys.AEADKey, keys.TopicOffer, "connector", raw, time.Now().Add(10*time.Minute), false); err == nil {
		t.Fatal("expected expired envelope to fail")
	}

	// Reflection cap: max 4 endpoints.
	many := []string{
		"[240e:1::1]:1001", "[240e:1::2]:1002", "[240e:1::3]:1003",
		"[240e:1::4]:1004", "[240e:1::5]:1005", "[240e:1::6]:1006",
	}
	if got := SanitizeEndpoints(many, false); len(got) != MaxSignalEndpoints {
		t.Fatalf("expected max %d endpoints, got %d", MaxSignalEndpoints, len(got))
	}
}

func TestPlaintextRemoteBrokerRejected(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := dialMQTT(ctx, "tcp://broker.emqx.io:1883"); err == nil {
		t.Fatal("expected plaintext tcp:// to non-loopback broker to be rejected")
	}
}

// startMockMQTTBroker spins up a tiny in-memory MQTT 3.1.1 broker on 127.0.0.1
// for deterministic, offline unit tests.
func startMockMQTTBroker(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mock broker listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var (
		mu   sync.Mutex
		subs = make(map[string][]net.Conn)
	)

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				for {
					pktType, payload, err := readMQTTPacket(br)
					if err != nil {
						return
					}
					switch pktType & 0xF0 {
					case mqttConnect:
						_, _ = conn.Write([]byte{mqttConnAck, 2, 0, 0})
					case mqttSubscribe & 0xF0:
						if len(payload) < 5 {
							return
						}
						pktID := payload[0:2]
						tlen := int(binary.BigEndian.Uint16(payload[2:4]))
						topic := string(payload[4 : 4+tlen])
						mu.Lock()
						subs[topic] = append(subs[topic], conn)
						mu.Unlock()
						_, _ = conn.Write([]byte{mqttSubAck, 3, pktID[0], pktID[1], 0})
					case mqttPublish:
						if len(payload) < 2 {
							continue
						}
						tlen := int(binary.BigEndian.Uint16(payload[0:2]))
						topic := string(payload[2 : 2+tlen])
						mu.Lock()
						targets := append([]net.Conn(nil), subs[topic]...)
						mu.Unlock()
						var pkt bytes.Buffer
						pkt.WriteByte(mqttPublish)
						encodeRemainingLen(&pkt, len(payload))
						pkt.Write(payload)
						for _, dst := range targets {
							_, _ = dst.Write(pkt.Bytes())
						}
					case mqttPingReq:
						_, _ = conn.Write([]byte{mqttPingResp, 0})
					case mqttDisconnect:
						return
					}
				}
			}(c)
		}
	}()
	return "tcp://" + ln.Addr().String()
}

func TestEndToEndEncryptedExchange(t *testing.T) {
	broker := startMockMQTTBroker(t)

	var tid, nonce [16]byte
	tid[0] = 0x42
	nonce[0] = 0x99
	keys := DeriveSessionKeys(tid, nonce, make([]byte, 32))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var gotOffer SignalPayload
	cleanup, err := SubscribeOffers(ctx, keys, Options{
		Servers:       []string{broker},
		AllowLoopback: true,
	}, func(offer SignalPayload, reply func([]string) error) {
		gotOffer = offer
		_ = reply([]string{"127.0.0.1:50002"})
	})
	if err != nil {
		t.Fatalf("SubscribeOffers: %v", err)
	}
	defer cleanup()

	ans, err := Exchange(ctx, keys, []string{"127.0.0.1:50001"}, Options{
		Servers:       []string{broker},
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if len(gotOffer.Endpoints) != 1 || gotOffer.Endpoints[0] != "127.0.0.1:50001" {
		t.Fatalf("listener got unexpected offer: %+v", gotOffer)
	}
	if len(ans.Endpoints) != 1 || ans.Endpoints[0] != "127.0.0.1:50002" {
		t.Fatalf("connector got unexpected answer: %+v", ans)
	}
}

func TestLivePublicBrokersIfEnabled(t *testing.T) {
	if os.Getenv("SYNACK_LIVE_BROKER_TEST") != "1" {
		t.Skip("set SYNACK_LIVE_BROKER_TEST=1 to probe live public TLS rendezvous brokers")
	}
	for _, srv := range []string{"broker.emqx.io:8883", "test.mosquitto.org:8886"} {
		t.Run(srv, func(t *testing.T) {
			var tid, nonce [16]byte
			tid[0] = byte(time.Now().UnixNano())
			nonce[0] = byte(time.Now().UnixNano() >> 8)
			keys := DeriveSessionKeys(tid, nonce, make([]byte, 32))
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			start := time.Now()
			cleanup, err := SubscribeOffers(ctx, keys, Options{Servers: []string{srv}}, func(_ SignalPayload, reply func([]string) error) {
				_ = reply([]string{"[2409:8a14:1::2]:49152"})
			})
			if err != nil {
				t.Fatalf("SubscribeOffers(%s): %v", srv, err)
			}
			defer cleanup()

			ans, err := Exchange(ctx, keys, []string{"[240e:40c:1::3]:50001"}, Options{Servers: []string{srv}})
			if err != nil {
				t.Fatalf("Exchange(%s): %v", srv, err)
			}
			t.Logf("LIVE OK %s roundtrip=%dms ans=%v", srv, time.Since(start).Milliseconds(), ans.Endpoints)
		})
	}
}
