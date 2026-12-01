package knowledge

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Проверяем свойства результата, а не конкретную реализацию выбора границ:
// каждая руна покрыта, чанк совпадает со срезом исходника, размер ограничен.
func TestSplitPreservesText(t *testing.T) {
	for _, text := range []string{
		strings.Repeat("Возврат возможен. Условия уточняйте! ", 30),
		"# Возврат\n\n" + strings.Repeat("Я😊", 80) + "\n\n# Доставка\n\nДругой раздел.",
		strings.Repeat("слово ", 300),
		"Первый абзац.\n\nВторой абзац содержит условия возврата.\n\nПоследний абзац.",
	} {
		chunks, err := Split(text, ChunkOptions{64, 12})
		if err != nil {
			t.Fatal(err)
		}
		runes := []rune(text)
		covered := make([]bool, len(runes))
		previousEnd := 0
		for index, chunk := range chunks {
			if chunk.Index != index || chunk.StartRune > previousEnd || chunk.EndRune <= previousEnd {
				t.Fatalf("пробел или нет продвижения: %+v", chunk)
			}
			if chunk.EndRune-chunk.StartRune > 64 {
				t.Fatal("превышен размер")
			}
			if chunk.Content != string(runes[chunk.StartRune:chunk.EndRune]) {
				t.Fatal("исходный текст изменён")
			}
			for pos := chunk.StartRune; pos < chunk.EndRune; pos++ {
				covered[pos] = true
			}
			previousEnd = chunk.EndRune
		}
		for pos, present := range covered {
			if !present {
				t.Fatalf("потерян символ %d", pos)
			}
		}
	}
}

// Здесь важны выбранная граница абзаца, точная длина overlap и разделение тем.
func TestSplitBoundaries(t *testing.T) {
	text := "# Возврат\n\n" + strings.Repeat("А", 28) + ".\n\n" + strings.Repeat("Б", 50) + ".\n\n# Доставка\n\nЗавтра."
	chunks, err := Split(text, ChunkOptions{64, 8})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(chunks[0].Content, "\n\n") {
		t.Fatal("не выбрана граница абзаца")
	}
	if chunks[1].StartRune != chunks[0].EndRune-8 {
		t.Fatal("неверное перекрытие")
	}
	last := chunks[len(chunks)-1]
	if last.Section != "Доставка" || !strings.HasPrefix(last.Content, "# Доставка") {
		t.Fatal("разделы смешались")
	}
}

func TestSplitInvalidOptions(t *testing.T) {
	for _, options := range []ChunkOptions{{0, 0}, {64, -1}, {64, 32}, {4001, 0}} {
		if _, err := Split("текст", options); err == nil {
			t.Fatalf("приняты настройки %+v", options)
		}
	}
	if _, err := Split(" \n", DefaultChunkOptions()); err == nil {
		t.Fatal("принят пустой текст")
	}
}

// Go сам подбирает новые входные строки. Для каждой сохраняются те же требования
// к покрытию и продвижению, что и в обычном тесте: это помогает найти редкие сочетания символов.
func FuzzSplitCoverage(f *testing.F) {
	f.Add("# Раздел\n\nПервое предложение. Второе предложение.")
	f.Add(strings.Repeat("😊", 100))
	f.Fuzz(func(t *testing.T, text string) {
		if strings.TrimSpace(text) == "" || len(text) > 10000 || !utf8.ValidString(text) {
			return
		}
		chunks, err := Split(text, ChunkOptions{64, 8})
		if err != nil {
			t.Fatal(err)
		}
		runes := []rune(text)
		end := 0
		for _, chunk := range chunks {
			if chunk.StartRune > end || chunk.EndRune <= end || chunk.EndRune-chunk.StartRune > 64 {
				t.Fatal("нарушены границы")
			}
			if chunk.Content != string(runes[chunk.StartRune:chunk.EndRune]) {
				t.Fatal("изменён текст")
			}
			end = chunk.EndRune
		}
		if end != len(runes) {
			t.Fatal("потерян хвост")
		}
	})
}
