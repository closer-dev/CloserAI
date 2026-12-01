// короткий пример: открыть файл → получить текст → разбить на чанки.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"closerai/internal/knowledge"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run показывает извлечение и разбиение отдельно от БД и моделей.
// Ошибки возвращаются в main, поэтому здесь успевают выполниться отложенные Close.
func run() error {
	filename := flag.String("file", "testdata/knowledge/text.txt", "Путь к TXT, MD или DOCX")
	defaults := knowledge.DefaultChunkOptions()
	size := flag.Int("size", defaults.MaxRunes, "Максимальное число рун в чанке")
	overlap := flag.Int("overlap", defaults.OverlapRunes, "Число общих рун соседних чанков")
	flag.Parse()
	file, err := os.Open(*filename)
	if err != nil {
		return err
	}
	defer file.Close()
	// Читаем один байт сверх лимита, чтобы Extract обнаружил слишком большой файл,
	// а не принял незаметно обрезанный документ за полный.
	data, err := io.ReadAll(io.LimitReader(file, knowledge.MaxFileBytes+1))
	if err != nil {
		return err
	}
	text, err := knowledge.Extract(*filename, data)
	if err != nil {
		return err
	}
	chunks, err := knowledge.Split(text, knowledge.ChunkOptions{MaxRunes: *size, OverlapRunes: *overlap})
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(chunks)
}
