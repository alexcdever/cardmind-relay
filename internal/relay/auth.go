package relay

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/session"
	"github.com/libp2p/go-libp2p/core/network"
)

const (
	authReadTimeout     = 10 * time.Second
	authWriteTimeout    = 10 * time.Second
	maxAuthMessageBytes = 16 << 10
)

type authRequest struct {
	Token string `json:"token"`
}

type authResponse struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

func (s *Service) handleAuthStream(stream network.Stream) {
	defer stream.Close()
	_ = stream.SetReadDeadline(time.Now().Add(authReadTimeout))
	_ = stream.SetWriteDeadline(time.Now().Add(authWriteTimeout))

	token, err := readAuthToken(stream)
	if err != nil {
		s.replyAuth(stream, authResponse{OK: false, Reason: "invalid_request"})
		return
	}
	claims, err := s.sessionSvc.VerifyToken(token)
	if err != nil {
		reason := "invalid_token"
		if errors.Is(err, session.ErrExpired) {
			reason = "expired"
		}
		s.replyAuth(stream, authResponse{OK: false, Reason: reason})
		return
	}
	remote := stream.Conn().RemotePeer()
	if claims.DeviceID != remote.String() {
		s.replyAuth(stream, authResponse{OK: false, Reason: "device_mismatch"})
		return
	}
	s.grants.Bind(remote, time.Unix(claims.ExpiresAt, 0))
	s.replyAuth(stream, authResponse{OK: true})
}

func readAuthToken(stream io.Reader) (string, error) {
	reader := bufio.NewReader(io.LimitReader(stream, maxAuthMessageBytes+1))
	line, err := reader.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && len(line) > 0) {
		return "", errors.New("auth message unavailable")
	}
	if len(line) > maxAuthMessageBytes {
		return "", errors.New("auth message too large")
	}
	fields, err := session.DecodeStrictObject([]byte(strings.TrimSpace(line)))
	if err != nil || len(fields) != 1 {
		return "", errors.New("invalid auth message")
	}
	raw, ok := fields["token"]
	if !ok {
		return "", errors.New("missing token")
	}
	var request authRequest
	if err := json.Unmarshal(raw, &request.Token); err != nil || request.Token == "" {
		return "", errors.New("invalid token")
	}
	return request.Token, nil
}

func (s *Service) replyAuth(stream io.Writer, response authResponse) {
	_ = json.NewEncoder(stream).Encode(response)
}
