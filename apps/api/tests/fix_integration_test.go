package tests

import (
	"bufio"
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	fix "github.com/munisp/cryptoengine/apps/api/internal/fix"
)

type fixTestClient struct {
	connection net.Conn
	reader     *bufio.Reader
	sequence   int
}

func newFIXTestClient(t *testing.T, address string) *fixTestClient {
	t.Helper()
	connection, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	return &fixTestClient{connection: connection, reader: bufio.NewReader(connection), sequence: 1}
}

func (c *fixTestClient) send(t *testing.T, messageType string, fields ...fix.Field) {
	t.Helper()
	body := []fix.Field{{Tag: "35", Value: messageType}, {Tag: "34", Value: strconv.Itoa(c.sequence)},
		{Tag: "49", Value: "TEST-CLIENT"}, {Tag: "56", Value: "ANYTIME"}, {Tag: "52", Value: time.Now().UTC().Format("20060102-15:04:05.000")}}
	body = append(body, fields...)
	_ = c.connection.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.connection.Write([]byte(fix.Encode(body))); err != nil {
		t.Fatal(err)
	}
	c.sequence++
}

func (c *fixTestClient) read(t *testing.T) fix.Message {
	t.Helper()
	_ = c.connection.SetReadDeadline(time.Now().Add(10 * time.Second))
	var raw strings.Builder
	for {
		field, err := c.reader.ReadString(1)
		if err != nil {
			t.Fatal(err)
		}
		raw.WriteString(field)
		if strings.HasPrefix(field, "10=") {
			message, err := fix.Parse(raw.String())
			if err != nil {
				t.Fatal(err)
			}
			return message
		}
	}
}

func (c *fixTestClient) logon(t *testing.T, userID, token string) fix.Message {
	t.Helper()
	c.send(t, "A", fix.Field{Tag: "98", Value: "0"}, fix.Field{Tag: "108", Value: "30"}, fix.Field{Tag: "141", Value: "Y"},
		fix.Field{Tag: "553", Value: userID}, fix.Field{Tag: "554", Value: token})
	return c.read(t)
}

func TestFIXOrderEntryCancelStatusAndReplay(t *testing.T) {
	system := newTestSystem(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	gateway := fix.NewGateway(system.exchange, system.auth)
	go func() { _ = gateway.Serve(ctx, listener) }()
	t.Cleanup(func() { cancel(); listener.Close() })

	client := newFIXTestClient(t, listener.Addr().String())
	logon := client.logon(t, "00000000-0000-4000-8000-000000000001", system.token)
	if logon.Fields["35"] != "A" || logon.Fields["34"] != "1" || logon.Fields["141"] != "Y" {
		t.Fatalf("FIX Logon failed: %v", logon.Fields)
	}
	marketOrder := []fix.Field{{Tag: "11", Value: "fix-market-0001"}, {Tag: "55", Value: "BTC-USD"},
		{Tag: "54", Value: "1"}, {Tag: "38", Value: "0.01"}, {Tag: "40", Value: "1"}, {Tag: "60", Value: "20261229-12:00:00.000"}}
	client.send(t, "D", marketOrder...)
	execution := client.read(t)
	if execution.Fields["35"] != "8" || execution.Fields["39"] != "2" || execution.Fields["14"] != "0.01" ||
		execution.Fields["151"] != "0" || execution.Fields["6"] != "67067" || execution.Fields["9000"] != "simulator" {
		t.Fatalf("unexpected FIX execution report: %v", execution.Fields)
	}
	orderID := execution.Fields["37"]
	client.send(t, "D", marketOrder...)
	replay := client.read(t)
	if replay.Fields["37"] != orderID || replay.Fields["39"] != "2" {
		t.Fatalf("FIX idempotent replay created a different execution: %v", replay.Fields)
	}
	var tradeCount int
	if err := system.db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM exchange_trades WHERE buy_order_id=$1`, orderID).Scan(&tradeCount); err != nil {
		t.Fatal(err)
	}
	if tradeCount != 1 {
		t.Fatalf("FIX replay posted %d trades", tradeCount)
	}

	client.send(t, "D", fix.Field{Tag: "11", Value: "fix-limit-0001"}, fix.Field{Tag: "55", Value: "BTC-USD"},
		fix.Field{Tag: "54", Value: "1"}, fix.Field{Tag: "38", Value: "0.02"}, fix.Field{Tag: "40", Value: "2"},
		fix.Field{Tag: "44", Value: "60000"}, fix.Field{Tag: "59", Value: "1"})
	resting := client.read(t)
	if resting.Fields["39"] != "0" || resting.Fields["151"] != "0.02" || resting.Fields["44"] != "60000" {
		t.Fatalf("resting FIX order was not acknowledged exactly: %v", resting.Fields)
	}
	client.send(t, "H", fix.Field{Tag: "11", Value: "fix-status-0001"}, fix.Field{Tag: "41", Value: "fix-limit-0001"})
	status := client.read(t)
	if status.Fields["39"] != "0" || status.Fields["41"] != "fix-limit-0001" || status.Fields["37"] != resting.Fields["37"] {
		t.Fatalf("FIX status request failed: %v", status.Fields)
	}
	client.send(t, "F", fix.Field{Tag: "11", Value: "fix-cancel-0001"}, fix.Field{Tag: "41", Value: "fix-limit-0001"},
		fix.Field{Tag: "55", Value: "BTC-USD"}, fix.Field{Tag: "54", Value: "1"})
	cancelled := client.read(t)
	if cancelled.Fields["39"] != "4" || cancelled.Fields["150"] != "4" || cancelled.Fields["37"] != resting.Fields["37"] {
		t.Fatalf("FIX cancellation failed: %v", cancelled.Fields)
	}
	client.send(t, "1", fix.Field{Tag: "112", Value: "heartbeat-proof"})
	if heartbeat := client.read(t); heartbeat.Fields["35"] != "0" || heartbeat.Fields["112"] != "heartbeat-proof" {
		t.Fatalf("FIX heartbeat failed: %v", heartbeat.Fields)
	}
	client.send(t, "5")
	if logout := client.read(t); logout.Fields["35"] != "5" {
		t.Fatalf("FIX logout failed: %v", logout.Fields)
	}

	rejectedClient := newFIXTestClient(t, listener.Addr().String())
	if rejected := rejectedClient.logon(t, "00000000-0000-4000-8000-000000000001", "invalid-token"); rejected.Fields["35"] != "5" {
		t.Fatalf("invalid FIX credentials were accepted: %v", rejected.Fields)
	}
}
