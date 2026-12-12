package tgapi

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"mime/multipart"
)

//go:embed art/welcome.jpg
var welcomeImage []byte

func (c *Client) welcomePhoto(ctx context.Context, token string, params map[string]any, result any) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for key, value := range params {
		switch key {
		case "text":
			key = "caption"
		case "entities":
			key = "caption_entities"
		case "link_preview_options":
			continue
		}
		text, ok := value.(string)
		if !ok {
			b, err := json.Marshal(value)
			if err != nil {
				return err
			}
			text = string(b)
		}
		if err := form.WriteField(key, text); err != nil {
			return err
		}
	}
	photo, err := form.CreateFormFile("photo", "welcome.jpg")
	if err != nil {
		return err
	}
	if _, err := photo.Write(welcomeImage); err != nil {
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}
	return c.callBody(ctx, token, "sendPhoto", form.FormDataContentType(), &body, result, requestTimeout)
}
