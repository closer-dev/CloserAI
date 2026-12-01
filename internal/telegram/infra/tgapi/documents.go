package tgapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"strconv"

	"closerai/internal/telegram/domain"
)

func (c *Client) SendDocuments(ctx context.Context, token string, chatID, replyTo int64, files []domain.OutgoingFile, caption string) error {
	if len(files) < 2 || len(files) > 10 {
		return errors.New("telegram: a document album must contain 2 to 10 files")
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
		return err
	}
	if replyTo > 0 {
		reply, err := json.Marshal(map[string]any{"message_id": replyTo, "allow_sending_without_reply": true})
		if err != nil {
			return err
		}
		if err := form.WriteField("reply_parameters", string(reply)); err != nil {
			return err
		}
	}
	type mediaDocument struct {
		Type      string `json:"type"`
		Media     string `json:"media"`
		Caption   string `json:"caption,omitempty"`
		ParseMode string `json:"parse_mode,omitempty"`
	}
	media := make([]mediaDocument, 0, len(files))
	for i, file := range files {
		field := fmt.Sprintf("document_%d", i)
		part, err := form.CreateFormFile(field, file.Name)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(part, file.Content); err != nil {
			return err
		}
		item := mediaDocument{Type: "document", Media: "attach://" + field}
		if i == 0 && caption != "" {
			item.Caption = caption
			item.ParseMode = "HTML"
		}
		media = append(media, item)
	}
	encoded, err := json.Marshal(media)
	if err != nil {
		return err
	}
	if err := form.WriteField("media", string(encoded)); err != nil {
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}
	return classify(c.callBody(ctx, token, "sendMediaGroup", form.FormDataContentType(), &body, nil, requestTimeout))
}
