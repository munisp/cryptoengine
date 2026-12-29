package fix

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/munisp/cryptoengine/apps/api/internal/domain"
	"github.com/munisp/cryptoengine/apps/api/internal/exchange"
	"github.com/munisp/cryptoengine/apps/api/internal/platform"
)

const targetCompID = "ANYTIME"

type Gateway struct {
	exchange *exchange.Service
	auth     *platform.AuthService
}

func NewGateway(exchangeService *exchange.Service, auth *platform.AuthService) *Gateway {
	return &Gateway{exchange: exchangeService, auth: auth}
}

func (g *Gateway) Serve(ctx context.Context, listener net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		session := &fixSession{gateway: g, connection: connection, reader: bufio.NewReader(connection), inbound: 1, outbound: 1, heartbeat: 30 * time.Second, done: make(chan struct{})}
		go session.serve(ctx)
	}
}

type fixSession struct {
	gateway       *Gateway
	connection    net.Conn
	reader        *bufio.Reader
	user          domain.User
	clientComp    string
	inbound       int64
	outbound      int64
	heartbeat     time.Duration
	authenticated bool
	version       string
	writeMu       sync.Mutex
	done          chan struct{}
}

func (s *fixSession) serve(ctx context.Context) {
	defer close(s.done)
	defer s.connection.Close()
	for {
		_ = s.connection.SetReadDeadline(time.Now().Add(3 * s.heartbeat))
		raw, err := readFIXMessage(s.reader)
		if err != nil {
			return
		}
		message, err := Parse(raw)
		if err != nil {
			return
		}
		s.clientComp = message.Fields["49"]
		if s.version != "" && message.Version != s.version {
			_ = s.send("5", Field{Tag: "58", Value: "BeginString changed during the session"})
			return
		}
		if message.Fields["56"] != targetCompID {
			_ = s.send("3", Field{Tag: "45", Value: message.Fields["34"]}, Field{Tag: "58", Value: "Invalid TargetCompID"})
			return
		}
		sequence, err := strconv.ParseInt(message.Fields["34"], 10, 64)
		if err != nil || sequence != s.inbound {
			_ = s.send("3", Field{Tag: "45", Value: message.Fields["34"]}, Field{Tag: "58", Value: "Invalid MsgSeqNum"})
			return
		}
		s.inbound++
		if !s.authenticated && message.Fields["35"] != "A" {
			_ = s.send("5", Field{Tag: "58", Value: "Logon required"})
			return
		}
		closeSession := s.handle(ctx, message)
		if closeSession {
			return
		}
	}
}

func readFIXMessage(reader *bufio.Reader) (string, error) {
	var raw strings.Builder
	for raw.Len() <= 64*1024 {
		field, err := reader.ReadString(1)
		raw.WriteString(field)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(field, "10=") {
			return raw.String(), nil
		}
	}
	return "", io.ErrShortBuffer
}

func (s *fixSession) handle(ctx context.Context, message Message) bool {
	switch message.Fields["35"] {
	case "A":
		if s.authenticated {
			return true
		}
		// Select the session envelope before validating Logon so rejects also use
		// the transport version requested by the counterparty.
		s.version = message.Version
		if message.Version == "FIX.5.0SP2" && message.Fields["1137"] != "9" {
			_ = s.send("5", Field{Tag: "58", Value: "FIX 5.0 SP2 requires DefaultApplVerID=9"})
			return true
		}
		user, err := s.gateway.auth.UserFromAuthorization(ctx, "Bearer "+message.Fields["554"])
		if err != nil || message.Fields["553"] == "" || user.ID != message.Fields["553"] {
			_ = s.send("5", Field{Tag: "58", Value: "Authentication failed"})
			return true
		}
		heartbeat, err := strconv.Atoi(message.Fields["108"])
		if err != nil || heartbeat < 10 || heartbeat > 120 {
			_ = s.send("5", Field{Tag: "58", Value: "HeartBtInt must be between 10 and 120 seconds"})
			return true
		}
		s.heartbeat = time.Duration(heartbeat) * time.Second
		s.user = user
		s.authenticated = true
		go s.heartbeatLoop(ctx)
		logonFields := []Field{{Tag: "98", Value: "0"}, {Tag: "108", Value: strconv.Itoa(heartbeat)}, {Tag: "141", Value: "Y"}}
		if message.Version == "FIX.5.0SP2" {
			logonFields = append(logonFields, Field{Tag: "1137", Value: "9"})
		}
		_ = s.send("A", logonFields...)
	case "0":
		return false
	case "1":
		_ = s.send("0", Field{Tag: "112", Value: message.Fields["112"]})
	case "D":
		s.newOrder(ctx, message)
	case "F":
		s.cancelOrder(ctx, message)
	case "H":
		s.orderStatus(ctx, message)
	case "V":
		s.marketData(ctx, message)
	case "5":
		_ = s.send("5")
		return true
	default:
		_ = s.send("3", Field{Tag: "45", Value: message.Fields["34"]}, Field{Tag: "58", Value: "Unsupported MsgType"})
	}
	return false
}

func (s *fixSession) newOrder(ctx context.Context, message Message) {
	input, err := orderInput(message.Fields)
	if err != nil {
		s.rejectOrder(message.Fields, err)
		return
	}
	order, err := s.gateway.exchange.PlaceOrder(ctx, s.user.ID, input)
	if err != nil {
		s.rejectOrder(message.Fields, err)
		return
	}
	s.executionReport(order, message.Fields["11"], "")
}

func (s *fixSession) cancelOrder(ctx context.Context, message Message) {
	original := message.Fields["41"]
	if original == "" || len(message.Fields["11"]) < 8 {
		s.cancelReject(message.Fields, "ClOrdID and OrigClOrdID are required")
		return
	}
	order, err := s.gateway.exchange.CancelOrderByClientID(ctx, s.user.ID, original)
	if err != nil {
		s.cancelReject(message.Fields, publicError(err))
		return
	}
	s.executionReport(order, message.Fields["11"], original)
}

func (s *fixSession) orderStatus(ctx context.Context, message Message) {
	original := message.Fields["41"]
	if original == "" || len(message.Fields["11"]) < 8 {
		s.rejectOrder(message.Fields, fmt.Errorf("ClOrdID and OrigClOrdID are required"))
		return
	}
	order, err := s.gateway.exchange.OrderByClientID(ctx, s.user.ID, original)
	if err != nil {
		s.rejectOrder(message.Fields, err)
		return
	}
	s.executionReport(order, message.Fields["11"], original)
}

func (s *fixSession) marketData(ctx context.Context, message Message) {
	requestID := message.Fields["262"]
	if requestID == "" || message.Fields["55"] == "" || message.Fields["263"] != "0" {
		_ = s.send("Y", Field{Tag: "262", Value: requestID}, Field{Tag: "281", Value: "0"},
			Field{Tag: "58", Value: "MDReqID, Symbol, and snapshot SubscriptionRequestType=0 are required"})
		return
	}
	snapshot, err := s.gateway.exchange.StreamSnapshot(ctx, message.Fields["55"])
	if err != nil {
		_ = s.send("Y", Field{Tag: "262", Value: requestID}, Field{Tag: "281", Value: "0"}, Field{Tag: "58", Value: publicError(err)})
		return
	}
	entries := []struct {
		kind   string
		levels []domain.OrderBookLevel
	}{{"0", snapshot.Book.Bids}, {"1", snapshot.Book.Asks}}
	count := len(snapshot.Book.Bids) + len(snapshot.Book.Asks)
	fields := []Field{{Tag: "262", Value: requestID}, {Tag: "55", Value: snapshot.MarketID},
		{Tag: "268", Value: strconv.Itoa(count)}, {Tag: "9001", Value: strconv.FormatInt(snapshot.Sequence, 10)}}
	position := 1
	for _, group := range entries {
		for _, level := range group.levels {
			price, _ := strconv.ParseUint(level.PriceTicks, 10, 64)
			quantity, _ := strconv.ParseUint(level.QuantityAtomic, 10, 64)
			fields = append(fields, Field{Tag: "269", Value: group.kind}, Field{Tag: "270", Value: formatDecimal(price)},
				Field{Tag: "271", Value: formatDecimal(quantity)}, Field{Tag: "290", Value: strconv.Itoa(position)})
			position++
		}
	}
	_ = s.send("W", fields...)
}

func orderInput(fields map[string]string) (domain.OrderRequest, error) {
	input := domain.OrderRequest{Market: fields["55"], ClientOrderID: fields["11"]}
	if len(input.ClientOrderID) < 8 || len(input.ClientOrderID) > 64 {
		return input, fmt.Errorf("ClOrdID must contain 8–64 characters")
	}
	switch fields["54"] {
	case "1":
		input.Side = "buy"
	case "2":
		input.Side = "sell"
	default:
		return input, fmt.Errorf("Side must be 1 (buy) or 2 (sell)")
	}
	quantity, err := parseDecimal(fields["38"])
	if err != nil || quantity == 0 {
		return input, fmt.Errorf("OrderQty must be a positive decimal with at most eight decimal places")
	}
	input.QuantityAtomic = quantity
	switch fields["40"] {
	case "1":
		input.OrderType = "market"
		input.TimeInForce = "IOC"
	case "2":
		input.OrderType = "limit"
	case "4":
		input.OrderType = "stop_limit"
	default:
		return input, fmt.Errorf("OrdType must be 1 (market), 2 (limit), or 4 (stop-limit)")
	}
	if input.OrderType != "market" {
		input.LimitPriceTicks, err = parseDecimal(fields["44"])
		if err != nil || input.LimitPriceTicks == 0 {
			return input, fmt.Errorf("Price must be a positive decimal with at most eight decimal places")
		}
		switch fields["59"] {
		case "", "1":
			input.TimeInForce = "GTC"
		case "3":
			input.TimeInForce = "IOC"
		case "4":
			input.TimeInForce = "FOK"
		case "6":
			input.TimeInForce = "GTD"
		default:
			return input, fmt.Errorf("unsupported TimeInForce")
		}
	}
	if input.OrderType == "stop_limit" {
		input.StopPriceTicks, err = parseDecimal(fields["99"])
		if err != nil || input.StopPriceTicks == 0 {
			return input, fmt.Errorf("StopPx must be a positive decimal with at most eight decimal places")
		}
	}
	return input, nil
}

func (s *fixSession) executionReport(order domain.ExchangeOrder, reportID, originalID string) {
	quantity, _ := strconv.ParseUint(order.QuantityAtomic, 10, 64)
	remaining, _ := strconv.ParseUint(order.RemainingAtomic, 10, 64)
	filled := uint64(0)
	if quantity >= remaining {
		filled = quantity - remaining
	}
	execType, status := "0", "0"
	switch order.Status {
	case "partially_filled":
		execType, status = "I", "1"
	case "filled":
		execType, status = "F", "2"
	case "cancelled", "expired":
		execType, status = "4", "4"
	case "pending_trigger":
		execType, status = "6", "6"
	}
	fields := []Field{
		{Tag: "11", Value: reportID}, {Tag: "37", Value: order.ID}, {Tag: "17", Value: uuid.NewString()},
		{Tag: "20", Value: "0"}, {Tag: "150", Value: execType}, {Tag: "39", Value: status},
		{Tag: "55", Value: order.Market}, {Tag: "54", Value: map[string]string{"buy": "1", "sell": "2"}[order.Side]},
		{Tag: "38", Value: formatDecimal(quantity)}, {Tag: "151", Value: formatDecimal(remaining)},
		{Tag: "14", Value: formatDecimal(filled)}, {Tag: "6", Value: averagePrice(order, filled)},
		{Tag: "60", Value: timestamp(time.Now())}, {Tag: "9000", Value: order.ProviderMode},
	}
	if originalID != "" {
		fields = append(fields, Field{Tag: "41", Value: originalID})
	}
	if order.LimitPriceTicks != "0" {
		price, _ := strconv.ParseUint(order.LimitPriceTicks, 10, 64)
		fields = append(fields, Field{Tag: "44", Value: formatDecimal(price)})
	}
	if order.StopPriceTicks != "0" {
		price, _ := strconv.ParseUint(order.StopPriceTicks, 10, 64)
		fields = append(fields, Field{Tag: "99", Value: formatDecimal(price)})
	}
	_ = s.send("8", fields...)
}

func averagePrice(order domain.ExchangeOrder, filled uint64) string {
	if filled == 0 {
		return "0"
	}
	quote, ok := new(big.Int).SetString(order.FilledQuoteMinor, 10)
	if !ok || quote.Sign() == 0 {
		return "0"
	}
	quote.Mul(quote, new(big.Int).SetUint64(100_000_000_000_000))
	quote.Quo(quote, new(big.Int).SetUint64(filled))
	if !quote.IsUint64() {
		return "0"
	}
	return formatDecimal(quote.Uint64())
}

func (s *fixSession) rejectOrder(fields map[string]string, cause error) {
	_ = s.send("8", Field{Tag: "11", Value: fields["11"]}, Field{Tag: "37", Value: "NONE"},
		Field{Tag: "17", Value: uuid.NewString()}, Field{Tag: "20", Value: "0"}, Field{Tag: "150", Value: "8"},
		Field{Tag: "39", Value: "8"}, Field{Tag: "55", Value: fields["55"]}, Field{Tag: "54", Value: fields["54"]},
		Field{Tag: "38", Value: fields["38"]}, Field{Tag: "40", Value: fields["40"]}, Field{Tag: "58", Value: publicError(cause)},
		Field{Tag: "60", Value: timestamp(time.Now())}, Field{Tag: "9000", Value: s.gateway.exchange.ProviderMode()})
}

func (s *fixSession) cancelReject(fields map[string]string, reason string) {
	_ = s.send("9", Field{Tag: "11", Value: fields["11"]}, Field{Tag: "41", Value: fields["41"]},
		Field{Tag: "39", Value: "8"}, Field{Tag: "102", Value: "1"}, Field{Tag: "58", Value: reason})
}

func publicError(err error) string {
	var domainError *domain.DomainError
	if errors.As(err, &domainError) {
		return domainError.Message
	}
	return "Order request could not be completed"
}

func timestamp(value time.Time) string { return value.UTC().Format("20060102-15:04:05.000") }

func (s *fixSession) send(messageType string, fields ...Field) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	body := []Field{{Tag: "35", Value: messageType}, {Tag: "34", Value: strconv.FormatInt(s.outbound, 10)},
		{Tag: "49", Value: targetCompID}, {Tag: "56", Value: s.clientComp}, {Tag: "52", Value: timestamp(time.Now())}}
	body = append(body, fields...)
	_ = s.connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
	version := s.version
	if version == "" {
		version = "FIX.4.4"
	}
	if _, err := io.WriteString(s.connection, EncodeVersion(version, body)); err != nil {
		return err
	}
	s.outbound++
	return nil
}

func (s *fixSession) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-ticker.C:
			if s.authenticated {
				_ = s.send("0")
			}
		}
	}
}
