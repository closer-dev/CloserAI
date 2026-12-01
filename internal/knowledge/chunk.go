package knowledge

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PipelineVersion входит в хеш документа. При изменении правил извлечения или
// разбиения версию нужно повысить, чтобы повторная индексация пересчитала векторы.
const PipelineVersion = "sections-v1"

// ChunkOptions задаёт размер в рунах — кодовых точках Unicode, а не байтах или
// токенах модели. OverlapRunes — длина хвоста, повторяемого в следующем чанке.
type ChunkOptions struct {
	MaxRunes     int
	OverlapRunes int
}

// DefaultChunkOptions возвращает единые настройки для индексации документов.
func DefaultChunkOptions() ChunkOptions { return ChunkOptions{MaxRunes: 1200, OverlapRunes: 180} }

// Chunk хранит текст и его положение в нормализованном документе.
// Index начинается с нуля; диапазон [StartRune, EndRune) не включает EndRune.
// Section сохраняет название раздела, даже когда заголовок уже остался в прошлом чанке.
type Chunk struct {
	Index     int    `json:"index"`
	Section   string `json:"section"`
	StartRune int    `json:"start_rune"`
	EndRune   int    `json:"end_rune"`
	Content   string `json:"content"`
}

type section struct {
	start, end int
	title      string
}

// Split: разделы → абзацы → предложения → предел размера → overlap → метаданные.
// Текст не склеивается заново: каждый чанк — непрерывный срез исходных рун.
func Split(text string, options ChunkOptions) ([]Chunk, error) {
	// Небольшое перекрытие оставляет место для нового текста в каждом окне.
	if options.MaxRunes < 32 || options.MaxRunes > 4000 || options.OverlapRunes < 0 || options.OverlapRunes >= options.MaxRunes/2 {
		return nil, fmt.Errorf("чанкер: размер 32..4000, overlap от 0 до половины размера (не включая)")
	}
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
		return nil, fmt.Errorf("чанкер: нужен непустой текст UTF-8")
	}
	// Срез байтов мог бы разорвать русскую букву внутри UTF-8; срез рун этого не делает.
	runes := []rune(text)
	var chunks []Chunk
	for _, part := range splitSections(runes) {
		// Сначала собираем границы, затем выбираем их для окон нужного размера.
		// Чанк не пересекает разделы, чтобы не смешивать разные темы документа.
		paragraphEnds, sentenceEnds := blockEnds(runes, part.start, part.end)
		for start := part.start; start < part.end; {
			end := min(start+options.MaxRunes, part.end)
			if end < part.end {
				// Ищем границу во второй половине окна: не создаём слишком маленькие
				// чанки и гарантируем продвижение после вычитания overlap.
				minimum := start + options.MaxRunes/2
				end = chooseChunkEnd(runes, paragraphEnds, sentenceEnds, minimum, end)
			}
			chunks = append(chunks, Chunk{
				Index: len(chunks), Section: part.title,
				StartRune: start, EndRune: end, Content: string(runes[start:end]),
			})
			// При превышении лимита отклоняем весь результат, не теряем хвост молча.
			if len(chunks) > 2000 {
				return nil, fmt.Errorf("чанкер: больше 2000 чанков, разделите документ")
			}
			if end == part.end {
				break
			}
			// Перекрытие — точный хвост предыдущего чанка; между разделами его нет.
			start = end - options.OverlapRunes
		}
	}
	return chunks, nil
}

// chooseChunkEnd пробует четыре варианта по порядку: абзац, предложение,
// пробел, жёсткий предел. Первый подходящий вариант сразу возвращается.
func chooseChunkEnd(text []rune, paragraphs, sentences []int, minimum, maximum int) int {
	if end := lastBoundary(paragraphs, minimum, maximum); end > 0 {
		return end
	}
	if end := lastBoundary(sentences, minimum, maximum); end > 0 {
		return end
	}
	for end := maximum; end > minimum; end-- {
		if unicode.IsSpace(text[end-1]) {
			return end
		}
	}
	return maximum
}

// splitSections распознаёт заголовки Markdown: от одного до шести # и пробел.
// Извлекатель DOCX приводит заголовки Word к такому же виду.
// Текст до первого заголовка образует раздел без названия; вложенность не строится.
func splitSections(text []rune) []section {
	var result []section
	current := section{}
	for start := 0; start < len(text); {
		end := start
		for end < len(text) && text[end] != '\n' {
			end++
		}
		line := strings.TrimSpace(string(text[start:end]))
		prefix := len(line) - len(strings.TrimLeft(line, "#"))
		if prefix >= 1 && prefix <= 6 && len(line) > prefix && line[prefix] == ' ' {
			if start > current.start {
				current.end = start
				result = append(result, current)
			}
			// Сам заголовок входит в текст нового раздела, а не удаляется из документа.
			current = section{start: start, title: strings.TrimSpace(line[prefix:])}
		}
		start = end + 1
	}
	current.end = len(text)
	if current.end > current.start {
		result = append(result, current)
	}
	return result
}

// blockEnds возвращает позиции сразу после разделителей, сохраняя порядок текста.
// Абзац заканчивается пустой строкой, в которой допустимы пробелы и табуляция.
// Предложения определяются по пунктуации: сокращения вроде «т. д.» не распознаются.
func blockEnds(text []rune, start, end int) (paragraphs, sentences []int) {
	for index := start; index < end; index++ {
		if text[index] == '\n' {
			next := index + 1
			for next < end && (text[next] == ' ' || text[next] == '\t') {
				next++
			}
			if next < end && text[next] == '\n' {
				paragraphs = append(paragraphs, next+1)
			}
		}
		if strings.ContainsRune(".!?…", text[index]) && (index+1 == end || unicode.IsSpace(text[index+1])) {
			sentences = append(sentences, index+1)
		}
	}
	return paragraphs, sentences
}

// lastBoundary выбирает самую дальнюю границу внутри допустимого окна.
// Список уже упорядочен; ноль означает, что нужно попробовать другой способ разрезания.
func lastBoundary(boundaries []int, minimum, maximum int) int {
	result := 0
	for _, boundary := range boundaries {
		if boundary > maximum {
			break
		}
		if boundary >= minimum {
			result = boundary
		}
	}
	return result
}
