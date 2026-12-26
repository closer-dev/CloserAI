package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

const (
	returnButton  = "📝 Оформить возврат"
	confirmReturn = "✅ Подтвердить заявку"
	editOrder     = "Изменить номер заказа"
	editReason    = "Изменить причину"
	cancelReturn  = "Отменить оформление"
)

// Anchor intent to the start so a question about policy does not open a form.
var startReturn = regexp.MustCompile(`^(?:(?:я )?хочу |мне нужно |мне надо |прошу )?(?:(?:оформить|оформите|оформи) (?:заявку на )?возврат|(?:вернуть|сдать) (?:товар|заказ|покупку))(?:$| [^?]+$)`)
var correctedOrder = regexp.MustCompile(`(?i)^(?:(?:ой|я ошибся|я ошиблась)[,.: ]+)?(?:исправьте номер(?: заказа)? на|(?:правильный |верный |новый )?номер заказа[ :—-]+)\s*[№#]?([\pL\pN./_-]+?)[.!]?$`)
var orderNumber = regexp.MustCompile(`^[\pL\pN][\pL\pN./_-]{0,63}$`)

func returnAction(msg domain.Message) string {
	switch msg.Text {
	case returnButton:
		return "/return"
	case confirmReturn:
		return "/confirm"
	case editOrder:
		return "/edit_order"
	case editReason:
		return "/edit_reason"
	case cancelReturn:
		return "/cancel"
	}
	if cmd := msg.Command(); cmd != "" {
		return cmd
	}
	text := strings.ToLower(strings.Join(strings.Fields(strings.Trim(msg.Text, " .!")), " "))
	switch text {
	case "подтвердить", "подтверждаю", "подтвердить заявку":
		return "/confirm"
	case "изменить номер заказа", "исправить номер заказа":
		return "/edit_order"
	case "изменить причину", "исправить причину":
		return "/edit_reason"
	case "передумал", "передумала":
		return "changed_mind"
	case "передумал оформлять возврат", "передумала оформлять возврат", "отмена", "отменить оформление":
		return "cancel_draft"
	}
	if startReturn.MatchString(text) {
		return "/return"
	}
	return ""
}

func returnStatus(form domain.ReturnRequest) string {
	state := "принята и ждёт специалиста"
	switch form.Status {
	case kernel.StatusOperator:
		state = "в работе у специалиста"
	case kernel.StatusClosed:
		state = "обращение закрыто"
	}
	stage := kernel.ReturnLabel(form.Stage)
	if form.Stage == "new" && form.Status == kernel.StatusOperator {
		stage = "на проверке"
	}
	return fmt.Sprintf("Заявка на возврат №%d · %s\nЗаказ: %s\nДиалог — %s", form.Number, stage, form.OrderNumber, state)
}

func draftPrompt(form domain.ReturnRequest) domain.ReturnPrompt {
	p := domain.ReturnPrompt{Keyboard: form.Step}
	switch form.Step {
	case domain.ReturnOrder:
		p.Body = "Укажите номер заказа так, как он записан в подтверждении покупки. Например, A-1042."
	case domain.ReturnReason:
		p.Body = "Укажите причину возврата для заказа " + form.OrderNumber + "."
	case domain.ReturnReview:
		p.Body = fmt.Sprintf("Проверьте заявку на возврат\n\nЗаказ: %s\nПричина: %s\n\nПодтвердите отправку или исправьте данные.", form.OrderNumber, form.Reason)
	}
	return p
}

func (s *Service) returnKeyboard(conv domain.Conversation, kind string) channel.Presentation {
	p := s.keyboard(conv.Status, false)
	switch kind {
	case domain.ReturnReview:
		p.Keyboard = [][]string{{confirmReturn}, {editOrder, editReason}, {cancelReturn}}
		p.Styles[confirmReturn] = channel.Success
	case domain.ReturnReason:
		p.Keyboard = [][]string{{editOrder, cancelReturn}}
	case domain.ReturnOrder:
		p.Keyboard = [][]string{{cancelReturn}}
	case domain.ReturnSubmitted:
		p.Keyboard = [][]string{{domain.ButtonStatus, domain.ButtonMenu}}
	}
	return p
}

// prepareReturn runs under the open conversation lock. Confirmation, the desk
// note, queue status, prompt and reply job all commit together.
func (s *Service) prepareReturn(ctx context.Context, conv domain.Conversation, msg domain.Message, last domain.ReturnPrompt) (bool, error) {
	form, err := s.repo.CurrentReturn(ctx, conv)
	if err != nil {
		return false, err
	}
	action := returnAction(msg)
	var prompt domain.ReturnPrompt
	switch {
	case form.Step == "":
		// Plain "подтверждаю" is also a perfectly normal message to an operator.
		if action == "/confirm" && msg.Text != confirmReturn && msg.Command() != "/confirm" {
			return false, nil
		}
		prompt, err = s.startOrTrackReturn(ctx, conv, action)
	case form.Step == domain.ReturnSubmitted:
		prompt = submittedPrompt(form, action)
	case conv.BotReplies():
		if action == "changed_mind" {
			action = "cancel_draft"
			if form.Step == domain.ReturnReason {
				action = ""
			} // A valid reason for returning an order.
		}
		if action == "" && kernel.RequestsOperator(msg.Text) {
			action = "/operator"
		}
		prompt, err = s.advanceReturn(ctx, conv, form, msg, action, last)
	}
	if err != nil || prompt.Body == "" {
		return false, err
	}
	prompt.MessageID, prompt.TelegramID = msg.ID, msg.TgMessageID
	return true, s.repo.SaveReturnPrompt(ctx, conv, prompt)
}

func (s *Service) startOrTrackReturn(ctx context.Context, conv domain.Conversation, action string) (domain.ReturnPrompt, error) {
	switch action {
	case "/status", "/confirm":
		last, err := s.repo.LastSubmittedReturn(ctx, conv)
		if err != nil {
			return domain.ReturnPrompt{}, err
		}
		if last.Number != 0 {
			return domain.ReturnPrompt{Body: statusMessage(conv) + "\n\nПоследняя заявка\n" + returnStatus(last)}, nil
		}
		if action == "/confirm" {
			return domain.ReturnPrompt{Body: "Нет заявки для подтверждения. Чтобы оформить возврат, выберите /return."}, nil
		}
	case "/return":
		if !conv.BotReplies() {
			return domain.ReturnPrompt{Body: statusMessage(conv) + "\nОпишите возврат в этом диалоге специалисту."}, nil
		}
		form := domain.ReturnRequest{Step: domain.ReturnOrder}
		err := s.repo.SaveReturn(ctx, conv, form)
		return draftPrompt(form), err
	}
	return domain.ReturnPrompt{}, nil
}

func submittedPrompt(form domain.ReturnRequest, action string) domain.ReturnPrompt {
	p := domain.ReturnPrompt{Body: returnStatus(form), Keyboard: domain.ReturnSubmitted}
	switch action {
	case "/status", "/return", "/confirm":
		return p
	case "/cancel", "/edit_order", "/edit_reason":
		p.Body += "\nЧтобы изменить отправленную заявку или отозвать её, напишите специалисту в этом чате."
		return p
	}
	return domain.ReturnPrompt{}
}

func (s *Service) advanceReturn(ctx context.Context, conv domain.Conversation, form domain.ReturnRequest, msg domain.Message, action string, last domain.ReturnPrompt) (domain.ReturnPrompt, error) {
	if action == "/operator" || action == "/cancel" || action == "cancel_draft" {
		if err := s.repo.DropReturnDraft(ctx, conv); err != nil {
			return domain.ReturnPrompt{}, err
		}
		if action == "/operator" {
			err := s.changeStatus(ctx, conv, kernel.StatusWaitingOperator, uuid.NullUUID{}, "Клиент попросил специалиста во время оформления возврата.")
			return domain.ReturnPrompt{Body: "Оформление отменено. Подключаю специалиста.\n" + reference(conv)}, err
		}
		return domain.ReturnPrompt{Body: "Оформление отменено. Заявка не отправлена."}, nil
	}
	if action == "/confirm" && form.Step == domain.ReturnReview && last.Keyboard == domain.ReturnReview && last.Delivered {
		form.Step = domain.ReturnSubmitted
		if err := s.repo.SaveReturn(ctx, conv, form); err != nil {
			return domain.ReturnPrompt{}, err
		}
		note := fmt.Sprintf("Заявка на возврат №%d\nЗаказ: %s\nПричина: %s", form.Number, form.OrderNumber, form.Reason)
		err := s.changeStatus(ctx, conv, kernel.StatusWaitingOperator, uuid.NullUUID{}, note)
		return domain.ReturnPrompt{Body: fmt.Sprintf("Заявка на возврат №%d принята.\nЗаказ: %s\nСпециалист рассмотрит заявку. Статус доступен в /status.", form.Number, form.OrderNumber), Keyboard: form.Step}, err
	}
	next := form
	var problem string
	switch action {
	case "/edit_order":
		next.Step = domain.ReturnOrder
	case "/edit_reason":
		if form.OrderNumber != "" {
			next.Step = domain.ReturnReason
		}
	case "":
		if !msg.Attachment {
			next, problem = fillReturnField(form, msg.Text)
		}
	}
	if next != form {
		if err := s.repo.SaveReturn(ctx, conv, next); err != nil {
			return domain.ReturnPrompt{}, err
		}
	}
	prompt := draftPrompt(next)
	if problem != "" {
		prompt.Body = problem
	}
	return prompt, nil
}

func fillReturnField(form domain.ReturnRequest, text string) (domain.ReturnRequest, string) {
	field := form.Step
	if correction := correctedOrder.FindStringSubmatch(text); correction != nil {
		field, text = domain.ReturnOrder, correction[1]
	}
	switch field {
	case domain.ReturnOrder:
		number := strings.TrimSpace(strings.TrimLeft(text, "№# "))
		if !orderNumber.MatchString(number) || strings.IndexFunc(number, unicode.IsDigit) < 0 {
			return form, "Пришлите один номер длиной до 64 символов, содержащий цифру. Допустимы буквы, точки, дефисы, / и _."
		}
		form.OrderNumber, form.Step = number, domain.ReturnReason
		if form.Reason != "" {
			form.Step = domain.ReturnReview
		}
	case domain.ReturnReason:
		if utf8.RuneCountInString(text) > 600 {
			return form, "Сократите описание причины до 600 символов."
		}
		form.Reason, form.Step = text, domain.ReturnReview
	}
	return form, ""
}
