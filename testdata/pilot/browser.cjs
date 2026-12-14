// Run against the isolated httptest server only. The test harness supplies authentication.
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const path = require("node:path");
const base = process.argv[2];
assert.match(base, /^http:\/\/127\.0\.0\.1:\d+$/);
const file = (name) => path.resolve(__dirname, "../../tmp/" + name + ".png");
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
    await page.locator(".bot-picker button").filter({ hasText: "@closer_test_bot" }).click();
    const tools = page.locator(".data-tools:visible");
    await tools.getByText("Доставка заказа", { exact: true }).waitFor();
    await tools.getByRole("button", { name: "Включить доступ" }).click();
    await click("Разрешить чтение");
    await tools.getByRole("button", { name: "Отключить доступ" }).waitFor();
    await tools.scrollIntoViewIfNeeded();
    await snap("data-tools");
    await page.setViewportSize({ width: 390, height: 844 });
    await tools.scrollIntoViewIfNeeded();
    await snap("data-tools-mobile");
    await tools.getByRole("button", { name: "Отключить доступ" }).click();
    await tools.getByRole("button", { name: "Включить доступ" }).waitFor();
    await page.locator(".bot-picker button").filter({ hasText: "@second_empty_bot" }).click();
    await tools.getByText(/Инструменты пока не настроены/).waitFor();
    assert.equal(await tools.locator(".data-tool").count(), 0);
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
