package app

import (
	"strings"

	"closerai/internal/kernel/channel"
)

type example struct {
	button   string
	question string
}

var demoExamples = []example{
	{deliveryButton, "Сколько времени занимает доставка после оплаты и сколько она стоит?"},
	{"🎁 Бесплатная доставка", "С какой суммы заказа курьерская доставка бесплатная?"},
	{returnsButton, "В какой срок и как можно оформить возврат товара?"},
	{"💳 Возврат денег", "Через сколько дней вернут деньги после приёмки товара складом?"},
	{pickupButton, "Сколько дней заказ хранится в пункте выдачи?"},
}

type section struct {
	style channel.TextStyle
	text  string
}

func guide(sections ...section) commandReply {
	text := make([]string, 0, len(sections))
	styles := make([]channel.TextStyle, 0, len(sections))
	for _, section := range sections {
		text = append(text, section.text)
		styles = append(styles, section.style)
	}
	return commandReply{text: strings.Join(text, "\n\n"), sections: styles}
}

func welcomeGuide() commandReply {
	return guide(
		section{channel.TextHeading, "👋 CloserAI · Поддержка"},
		section{channel.TextPlain, "Задайте вопрос своими словами. Можно писать в несколько сообщений: пока я готовлю ответ, присылайте уточнения сюда."},
		section{channel.TextQuote, "«Сколько идёт доставка?» → «В Казань»"},
		section{channel.TextPlain, "📝 /return — оформить заявку на возврат\n📚 Вопросы — готовые примеры\n📂 Мои файлы — загрузка и вопросы по документам\n👤 Специалист — помощь человека"},
	)
}

func helpGuide() commandReply {
	return guide(
		section{channel.TextHeading, "💬 Что можно спросить у CloserAI"},
		section{channel.TextPlain, "Можно дописать детали, пока я печатаю. Чтобы вернуться к прошлой теме, нажмите «Ответить» на моём сообщении и задайте уточнение."},
		section{channel.TextHeading, "📚 По базе знаний"},
		section{channel.TextQuote, "Сколько длится доставка?\nКак оформить возврат?"},
		section{channel.TextHeading, "📎 По своему документу"},
		section{channel.TextPlain, "Пришлите файл и дождитесь, пока он будет готов в /files. Затем задайте вопрос по файлу командой /doc."},
		section{channel.TextCode, "/doc Какие сроки указаны в документе?"},
		section{channel.TextPlain, "📝 /return — оформить возврат, /status — проверить заявку\n🧪 /testfiles — документы и HTML-памятка\n↗️ /share — использовать бота в других чатах\n👤 /operator — позвать специалиста"},
	)
}

func examplesGuide() commandReply {
	lines := make([]string, 0, len(demoExamples))
	for _, example := range demoExamples {
		lines = append(lines, "• "+example.question)
	}
	reply := guide(
		section{channel.TextHeading, "📚 Вопросы для проверки"},
		section{channel.TextPlain, "Выберите тему кнопкой или напишите вопрос своими словами. Примеры используют демо-базу магазина «Север»."},
		section{channel.TextQuote, strings.Join(lines, "\n")},
		section{channel.TextPlain, "Хотите проверить загрузку документов? Заберите TXT, MD и памятку через /testfiles."},
	)
	reply.showTopics = true
	return reply
}
