package support

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"closerai/internal/kernel"
	"github.com/jackc/pgx/v5"
)

type Transcriber struct{ Endpoint, Key, Model string }

func (t Transcriber) Transcribe(ctx context.Context, data []byte) (string, error) {
	u, err := url.Parse(t.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("распознавание не настроено")
	}
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	p, err := m.CreateFormFile("file", "voice.ogg")
	if err != nil {
		return "", err
	}
	if _, err = p.Write(data); err != nil {
		return "", err
	}
	if err = m.WriteField("model", t.Model); err != nil {
		return "", err
	}
	if err = m.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Endpoint, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", m.FormDataContentType())
	if t.Key != "" {
		req.Header.Set("Authorization", "Bearer "+t.Key)
	}
	client := http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", errors.New("сервис распознавания недоступен")
	}
	var v struct {
		Text string `json:"text"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&v); err != nil {
		return "", err
	}
	v.Text = strings.TrimSpace(v.Text)
	if v.Text == "" || !utf8.ValidString(v.Text) || strings.ContainsRune(v.Text, 0) || utf8.RuneCountInString(v.Text) > 4096 {
		return "", errors.New("не удалось разобрать запись")
	}
	return v.Text, nil
}
func (s *Service) Voice(ctx context.Context, c kernel.SupportChat, input string, spoken bool, problem string) (string, kernel.SupportReply, error) {
	q := s.q(ctx)
	if problem != "" {
		return "[Голосовое сообщение]", say(problem), nil
	}
	var transcript string
	var editing bool
	err := q.QueryRow(ctx, "SELECT transcript,editing FROM support_voice_drafts WHERE conversation_id=$1", c.ConversationID).Scan(&transcript, &editing)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", kernel.SupportReply{}, err
	}
	action := strings.ToLower(strings.TrimSpace(input))
	if !spoken && transcript != "" {
		switch action {
		case "/voice_ok":
			_, err = q.Exec(ctx, "DELETE FROM support_voice_drafts WHERE conversation_id=$1", c.ConversationID)
			return transcript, kernel.SupportReply{}, err
		case "/voice_cancel", "/cancel", "/operator":
			_, err = q.Exec(ctx, "DELETE FROM support_voice_drafts WHERE conversation_id=$1", c.ConversationID)
			if action == "/operator" {
				return input, kernel.SupportReply{}, err
			}
			return input, say("Голосовое сообщение отменено."), err
		case "/voice_edit":
			_, err = q.Exec(ctx, "UPDATE support_voice_drafts SET editing=true WHERE conversation_id=$1", c.ConversationID)
			return input, say("Напишите исправленный текст целиком."), err
		}
	}
	if !spoken && !editing {
		return input, kernel.SupportReply{}, nil
	}
	needReview := editing || strings.IndexFunc(input, unicode.IsDigit) >= 0 || strings.HasPrefix(input, "/") || kernel.RequestsOperator(input)
	if spoken && !needReview {
		// Spoken input can be an answer to a form or a transaction command.
		// Only questions outside an active workflow may pass through directly.
		err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM return_requests WHERE conversation_id=$1 AND step<>'submitted') OR EXISTS(SELECT FROM support_diagnoses WHERE conversation_id=$1)`, c.ConversationID).Scan(&needReview)
		if err != nil {
			return "", kernel.SupportReply{}, err
		}
		lower := strings.ToLower(input)
		needReview = needReview || !strings.ContainsAny(input, "?") && !strings.HasPrefix(lower, "как") && !strings.HasPrefix(lower, "сколько") && !strings.HasPrefix(lower, "где") && !strings.HasPrefix(lower, "когда")
	}
	if !needReview {
		if transcript != "" {
			_, err = q.Exec(ctx, "DELETE FROM support_voice_drafts WHERE conversation_id=$1", c.ConversationID)
			if err != nil {
				return "", kernel.SupportReply{}, err
			}
		}
		return input, kernel.SupportReply{}, nil
	}
	if len(input) > 16384 {
		return input, say("Сократите исправление до 4096 символов."), nil
	}
	_, err = q.Exec(ctx, `INSERT INTO support_voice_drafts VALUES($1,$2,false) ON CONFLICT(conversation_id) DO UPDATE SET transcript=excluded.transcript,editing=false`, c.ConversationID, input)
	return input, say("Я услышал:\n"+input+"\nПроверьте текст и номер заказа.", []string{"/voice_ok", "/voice_edit", "/voice_cancel"}), err
}
