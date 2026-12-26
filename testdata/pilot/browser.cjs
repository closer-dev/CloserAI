// Run against the isolated httptest server only. The test harness supplies authentication.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const path = require("node:path");
const base = process.argv[2];
assert.match(base, /^http:\/\/127\.0\.0\.1:\d+$/);
const file = (name) =>
  path.resolve(
    process.env.PILOT_SCREENSHOTS || path.join(__dirname, "../../tmp"),
    name + ".png",
  );
(async () => {
  const browser = await chromium.launch({
    executablePath: process.env.PILOT_CHROMIUM,
  });
  const page = await browser.newPage({
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
  });
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("response", (r) => {
    if (r.status() >= 400 && r.url().includes("/api/"))
      errors.push(r.status() + " " + new URL(r.url()).pathname);
  });
  page.setDefaultTimeout(9000);
  await page.addInitScript(() =>
    localStorage.setItem("closerai.theme", "dark"),
  );
  const click = (name) =>
    page.getByRole("button", { name, exact: true }).first().click();
  const see = (text) => page.getByText(text, { exact: true }).first().waitFor();
  const snap = async (name) => {
    await page.screenshot({ path: file(name) });
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    assert.ok(overflow <= 1, name + " overflow " + overflow);
  };
  try {
    await page.goto(base + "/");
    await page.locator(".inbox-rows button").first().click();
    await page
      .locator(".message-bot summary")
      .filter({ hasText: "Сообщить об ошибке" })
      .first()
      .click();
    await page
      .locator("textarea[name=note]:visible")
      .fill("Проверить новый порог доставки");
    await click("Отправить владельцу");
    await see("Отметка отправлена");
    await page.goto(base + "/knowledge/");
    const search = page.getByLabel("Поиск документа");
    await search.fill("несуществующееназваниедокумента");
    await see("Документы не найдены.");
    await search.clear();
    await click("Что исправить");
    await page
      .getByText("Добавить контрольный вопрос", { exact: true })
      .first()
      .click();
    await page.locator("[name=expected]:visible").fill("349 ₽");
    await click("Сохранить вопрос");
    await see("Проверить действующую версию");
    await snap("pilot-issues");
    await click("Обновить документ");
    await page.route("https://shop.example/faq", (route) =>
      route.fulfill({
        contentType: "text/html; charset=utf-8",
        headers: { "Access-Control-Allow-Origin": "*" },
        body: "<nav>Меню</nav><main><p>Обмен за 12 дней</p><script>window.injected = true</script></main>",
      }),
    );
    const source = page.getByText("Импорт с сайта или из текста", {
      exact: true,
    });
    await source.click();
    await page
      .getByPlaceholder("https://shop.example/faq")
      .fill("https://shop.example/faq");
    await click("Загрузить страницу");
    const imported = page.getByPlaceholder("Проверьте текст правила");
    await page.waitForFunction(
      () =>
        document.querySelector(
          'textarea[placeholder="Проверьте текст правила"]',
        )?.value === "Обмен за 12 дней",
    );
    assert.equal(await imported.inputValue(), "Обмен за 12 дней");
    assert.equal(await page.evaluate(() => window.injected), undefined);
    await page
      .getByLabel("Документ для сравнения")
      .selectOption({ label: "Заменить · Север.txt" });
    await page.getByText(/Сравнить с индексом/).waitFor();
    await source.click();
    const upload = async (name) => {
      const document = page.locator("select[name=document]");
      await document.selectOption({ label: "Север.txt" });
      await page.locator("input[type=file]").setInputFiles({
        name: name.replace(
          ".txt",
          "-" + "сверхдлинноеназвание".repeat(4) + ".txt",
        ),
        mimeType: "text/plain",
        buffer: require("node:fs").readFileSync(path.join(__dirname, name)),
      });
      await click("Загрузить черновик");
      await see("Проверить до и после");
    };
    const check = async (amount, expected) => {
      const entry = page.getByLabel("Контрольный вопрос", { exact: true });
      await entry.fill(
        "Сколько стоит курьерская доставка на " + amount + " ₽?",
      );
      await page.getByLabel("Текстовый ориентир").fill(expected);
      await click("Проверить до и после");
      const item = page.locator(".pilot-item").filter({ hasText: amount });
      await item
        .locator(".status-pill")
        .filter({ hasText: /Ошибка|Пройдено|Нужна проверка/ })
        .first()
        .waitFor();
      return item;
    };
    await upload("delivery-wrong.txt");
    const bad = await check(6000, "бесплатна");
    await bad.getByText("Ошибка", { exact: true }).waitFor();
    assert.ok(
      await page
        .getByRole("button", { name: "Опубликовать версию" })
        .isDisabled(),
    );
    await bad.scrollIntoViewIfNeeded();
    await snap("pilot-blocked");
    await upload("delivery-6000.txt");
    await page
      .locator(".revision-row[aria-pressed=true]")
      .filter({ hasText: "delivery-6000" })
      .waitFor();
    const good = await check(5999, "349 ₽");
    await good.getByRole("button", { name: "Подтверждаю ответ" }).click();
    await good.getByText("Пройдено", { exact: true }).waitFor();
    for (const sum of [6000, 6001]) await check(sum, "бесплатна");
    for (const width of [360, 390, 768, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await good.scrollIntoViewIfNeeded();
      await snap("pilot-" + width);
    }
    await page.setViewportSize({ width: 390, height: 844 });
    await click("Опубликовать версию");
    await click("Подтвердить публикацию");
    await see("Создать черновик из предыдущей версии");
    await click("Что исправить");
    await click("Проверить действующую версию");
    await see("Условие найдено");
    await click("Подтвердить исправление");
    await page.getByText(/Подтверждено владельцем/).waitFor();
    await click("Итоги и расходы");
    await see("Расходы на ИИ");
    await snap("pilot-report");
    await page
      .getByText(/Тема неизвестна ·/)
      .first()
      .click();
    await page
      .getByText(/Как продлить хранение|Можно продлить хранение/)
      .first()
      .waitFor();
    const download = page.waitForEvent("download");
    await click("Скачать итоги CSV");
    const csv = require("node:fs").readFileSync(
      await (await download).path(),
      "utf8",
    );
    assert.match(csv, /48 часов/);
    assert.doesNotMatch(csv, /продлить хранение|983745/);
    const picker = page.locator(".pilot-actions select").first();
    await picker.selectOption({ label: "@second_empty_bot" });
    await page
      .locator(".pilot-metrics")
      .getByText("0 из 0", { exact: true })
      .waitFor();
    assert.equal(
      await page
        .locator(".pilot-item")
        .filter({ hasText: "До изменения" })
        .count(),
      0,
    );
    await page.setViewportSize({ width: 1440, height: 900 });
    await click("Включить светлую тему");
    await click("Доступ");
    await page.getByLabel("Только выбранные документы").check();
    await page.getByText(/Ничего не выбрано/).waitFor();
    await snap("pilot-light");
    await page.goto(base + "/settings/");
    await page
      .locator(".bot-picker button")
      .filter({ hasText: "@closer_test_bot" })
      .click();
    const tools = page.locator(".data-tools:visible");
    await tools.getByText("Доставка заказа", { exact: true }).waitFor();
    await tools.getByText("Настроить поля и проверить доступ").click();
    await tools.getByRole("button", { name: "3. Разрешить чтение" }).click();
    await click("Разрешить чтение");
    await tools.getByRole("button", { name: "Отключить доступ" }).waitFor();
    await tools.scrollIntoViewIfNeeded();
    await snap("data-tools");
    await page.setViewportSize({ width: 390, height: 844 });
    await tools.scrollIntoViewIfNeeded();
    await snap("data-tools-mobile");
    await tools.getByRole("button", { name: "Отключить доступ" }).click();
    await tools
      .getByRole("button", { name: "Отключить доступ" })
      .waitFor({ state: "hidden" });
    await page
      .locator(".bot-picker button")
      .filter({ hasText: "@second_empty_bot" })
      .click();
    await tools.getByText(/Инструменты пока не настроены/).waitFor();
    assert.equal(await tools.locator(".data-tool").count(), 0);
    const chooseBot = async () =>
      page
        .getByLabel("Бот", { exact: true })
        .selectOption({ label: "@closer_test_bot" });
    await page.goto(base + "/operations/");
    await chooseBot();
    await see("Проверка перед показом");
    await snap("ops-mobile");
    await click("Сервисы");
    await see("Филиалы");
    await snap("services-mobile");
    await page.setViewportSize({ width: 1360, height: 910 });
    await click("Состояние");
    await snap("ops");
    await click("База и 1С");
    await page.getByText("1С · импорт заказов из XML").click();
    await page.locator("input[type=file]").setInputFiles({
      name: "orders.xml",
      mimeType: "application/xml",
      buffer: Buffer.from(
        '<orders updated_at="2025-01-01T10:00:00Z"><order reference="C-155" status="Готов" revision="1"/></orders>',
      ),
    });
    await page.getByText(/Данные старше суток/).waitFor();
    await click("Подтвердить импорт");
    await click("Импортировать");
    await see("Обработано заказов · 1");
    await click("Каналы и сценарии");
    await click("Магазин");
    await page.getByPlaceholder("Пример вопроса").fill("Где моя посылка");
    await click("Проверить");
    await page
      .getByRole("status")
      .filter({ hasText: "Привязанные заказы" })
      .waitFor();
    await snap("flow");
    await click("Включить виджет");
    await click("Включить");
    const widget = page.getByRole("link", { name: /Проверить чат/ });
    await widget.waitFor();
    const visitor = await browser.newPage({
      viewport: { width: 360, height: 580 },
    });
    await visitor.goto(await widget.getAttribute("href"));
    await visitor
      .getByPlaceholder("Ваш вопрос")
      .fill("Хочу узнать про обмен на сайте");
    await visitor.getByRole("button", { name: "Отправить" }).click();
    await visitor
      .getByText(/Вопрос передан специалисту/)
      .waitFor({ timeout: 8000 });
    await visitor.screenshot({ path: file("visitor") });
    await page.goto(base + "/work/");
    await chooseBot();
    const incoming = page
      .locator("article")
      .filter({ hasText: "Хочу узнать про обмен на сайте" });
    await incoming.first().waitFor();
    await snap("work");
    await incoming.getByRole("link").first().click();
    await page.getByRole("heading", { name: "Посетитель сайта" }).waitFor();
    await click("Взять диалог");
    await page.getByLabel("Ответ клиенту").waitFor();
    await click("Проверить черновик");
    await see("Следующий шаг");
    assert.ok(
      (await page.getByLabel("Черновик", { exact: true }).inputValue()).trim(),
    );
    await page.getByText("История обращений", { exact: true }).click();
    await page.getByPlaceholder("Поиск по переписке").fill("обмен на сайте");
    await page
      .locator("dialog details article")
      .filter({ hasText: "Хочу узнать про обмен на сайте" })
      .first()
      .waitFor();
    await page.getByText("История обращений", { exact: true }).click();
    await click("Отклонить");
    await see("Сохранено");
    await snap("case");
    await page.setViewportSize({ width: 390, height: 844 });
    await snap("case-mobile");
    await click("Закрыть карточку");
    await page.getByLabel("Ответ клиенту").fill("Уточню сегодня до обеда.");
    await click("Отправить ответ");
    await see("Создать задачу");
    await click("Создать задачу");
    await page.locator("input[name=due]").last().fill("2035-02-20T10:00");
    await click("Назначить себе");
    await see("Сохранено");
    await click("Закрыть карточку");
    await visitor
      .getByText("Уточню сегодня до обеда.")
      .waitFor({ timeout: 8000 });
    await visitor.close();
    await click("Закрыть");
    await page.goto(base + "/tickets/");
    await chooseBot();
    await click("Новая заявка");
    await page.locator("input[name=title]").fill("Согласование обмена");
    await click("Создать заявку");
    await page.locator("select[name=state]").selectOption("working");
    await page.locator("textarea[name=note]").fill("Передано в магазин");
    await click("Сохранить изменения");
    await see("Передано в магазин");
    await snap("tickets-mobile");
    await page.setViewportSize({ width: 1366, height: 850 });
    await page.evaluate(() => window.scrollTo(0, 0));
    await snap("tickets");
    await page.goto(base + "/knowledge/");
    await click("Самообучение");
    await see("Темы за 30 дней");
    await snap("learning");
    await page.setViewportSize({ width: 390, height: 844 });
    await snap("learning-mobile");
    await page.goto(base + "/operations/");
    await see("Мониторинг");
    await chooseBot();
    await click("Каналы и сценарии");
    await click("Отключить виджет");
    await click("Отключить");
    await see("Включить виджет");
    assert.deepEqual(errors, []);
    console.log("Pilot browser flow passed");
  } catch (e) {
    await page.screenshot({ path: file("pilot-error") });
    console.error(
      errors,
      (await page.locator("body").innerText()).slice(-1400),
    );
    throw e;
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
