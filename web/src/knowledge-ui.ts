export function uploadProblem(files: ArrayLike<Pick<File, "name" | "size">>): string {
  if (files.length > 1) return "Выберите один документ за раз.";
  const file = files[0];
  if (!file) return "";
  if (!/\.(pdf|txt|md|docx)$/i.test(file.name)) return "Выберите файл PDF, TXT, MD или DOCX.";
  if (!file.size) return "Файл пуст. Выберите документ с текстом.";
  if (file.size > 10 * 1024 * 1024) return "Файл больше 10 МБ.";
  return "";
}

export function handoffExplanation(reason?: string, stage?: string): { heading: string; detail: string } {
  if (reason === "model_unavailable") {
    return {
      heading: stage === "search" ? "Поиск по базе временно недоступен" : "Модель ответа временно недоступна",
      detail: "Повторите проверку чуть позже. В Telegram бот предложил бы позвать специалиста.",
    };
  }
  if (reason === "no_relevant_context") {
    return {
      heading: "В базе не хватило данных для ответа",
      detail: "Уточните вопрос или добавьте документ с нужной информацией.",
    };
  }
  return {
    heading: "Диалог перешёл бы к специалисту",
    detail: reason === "operator_requested" ? "Клиент попросил подключить человека." : "",
  };
}
