// Browser tests for overlay/gmark.js (0001 spec §12.2 and 0002 spec §12.2),
// against the real gmark server. Touch drags use CDP Input.dispatchTouchEvent,
// because Playwright's touchscreen helper only taps.
const fs = require("node:fs");
const path = require("node:path");
const { test, expect } = require("./fixtures");

const MOBILE = { viewport: { width: 412, height: 915 }, hasTouch: true, isMobile: true, deviceScaleFactor: 2.625 };

const BLUE = "rgb(47, 111, 237)";
const RED = "rgb(229, 72, 77)";
const WHITE = "rgb(255, 255, 255)";
const NOT_CONFIRMED = "save not confirmed; check the marks before saving again";

// --- helpers ---

const button = (page) => page.locator(".gmark-button");
const cancelButton = (page) => page.locator(".gmark-cancel");
const recordButton = (page) => page.locator(".gmark-record");
const draftOutline = (page) => page.locator(".gmark-draft-mark");
const badges = (page) => page.locator(".gmark-badge");
const message = (page) => page.locator(".gmark-msg");

function isMarksList(gm) {
  return (res) => res.request().method() === "GET" && res.url().startsWith(`${gm.base}/marks?`);
}

// posts records every POST /marks the page sends.
function posts(page, gm) {
  const list = [];
  page.on("request", (r) => r.method() === "POST" && r.url() === `${gm.base}/marks` && list.push(r));
  return list;
}

// open loads a page, optionally with an enable link, and waits until the
// overlay has loaded the saved marks.
async function open(page, gm, file = "index.html", tok = gm.token) {
  await Promise.all([page.waitForResponse(isMarksList(gm)), page.goto(gm.url(file, tok))]);
  await expect(button(page)).toBeVisible();
}

function overlayState(page) {
  return page.evaluate(() => {
    const host = document.querySelector("gmark-overlay");
    if (!host) return "none";
    return host.shadowRoot.querySelector(".gmark-root").className.replace("gmark-root gmark-", "");
  });
}

async function arm(page, touch = false) {
  if (touch) await button(page).tap();
  else await button(page).click();
  await expect.poll(() => overlayState(page)).toBe("armed");
}

async function waitDraft(page) {
  await expect.poll(() => overlayState(page)).toBe("draft");
}

// confirm waits for the draft made by the last gesture and taps the check.
async function confirm(page, touch = false) {
  await waitDraft(page);
  if (touch) await button(page).tap();
  else await button(page).click();
}

async function waitForMarks(gm, n) {
  await expect.poll(() => gm.marks().length).toBe(n);
  return gm.marks();
}

async function waitIdle(page) {
  await expect.poll(() => overlayState(page)).toBe("idle");
}

async function center(page, selector) {
  const box = await page.locator(selector).boundingBox();
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

async function touch(page) {
  const cdp = await page.context().newCDPSession(page);
  const send = (type, points) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: points });
  return {
    start: (x, y) => send("touchStart", [{ x, y, id: 1 }]),
    move: (x, y) => send("touchMove", [{ x, y, id: 1 }]),
    end: () => send("touchEnd", []),
    async drag(from, to, steps = 10) {
      await this.start(from.x, from.y);
      for (let i = 1; i <= steps; i++) {
        await this.move(from.x + ((to.x - from.x) * i) / steps, from.y + ((to.y - from.y) * i) / steps);
      }
      await this.end();
    }
  };
}

async function mouseDrag(page, from, to) {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(to.x, to.y, { steps: 10 });
  await page.mouse.up();
}

const storedToken = (page) => page.evaluate(() => localStorage.getItem("gmark.token"));

// look returns the computed colours and text of an overlay control.
function look(locator) {
  return locator.evaluate((el) => {
    const s = getComputedStyle(el);
    const dot = getComputedStyle(el, "::before");
    return {
      background: s.backgroundColor,
      border: s.borderTopColor,
      borderStyle: s.borderTopStyle,
      color: s.color,
      text: el.textContent,
      dot: dot.content === "none" ? "" : dot.backgroundColor
    };
  });
}

// --- enabling ---

test("enable link stores the token, removes the fragment, and mounts under <html>", async ({ page, gm }) => {
  await page.goto(gm.url("index.html?plan=pro", gm.token));
  await expect(button(page)).toBeVisible();
  expect(page.url()).toBe(`${gm.origin}/index.html?plan=pro`);
  expect(await storedToken(page)).toBe(gm.token);
  const layout = await page.evaluate(() => ({
    last: document.documentElement.lastElementChild.localName,
    shadow: !!document.querySelector("gmark-overlay").shadowRoot,
    inBody: !!document.body.querySelector("gmark-overlay"),
    position: getComputedStyle(document.querySelector("gmark-overlay")).position
  }));
  expect(layout).toEqual({ last: "gmark-overlay", shadow: true, inBody: false, position: "fixed" });
  expect(await overlayState(page)).toBe("idle");
});

test("without a token nothing is drawn and no request is made", async ({ page, gm }) => {
  const requests = [];
  page.on("request", (r) => r.url().includes("/marks") && requests.push(r.url()));
  await page.goto(gm.url());
  await page.waitForLoadState("load");
  await page.waitForTimeout(300);
  expect(await page.locator("gmark-overlay").count()).toBe(0);
  expect(requests).toEqual([]);
});

test("adding the fragment to an open tab enables the overlay (hashchange)", async ({ page, gm }) => {
  await page.goto(gm.url());
  expect(await page.locator("gmark-overlay").count()).toBe(0);
  await page.evaluate((t) => (location.hash = "#gmark=" + t), gm.token);
  await expect(button(page)).toBeVisible();
  expect(page.url()).toBe(`${gm.origin}/index.html`);
  expect(await storedToken(page)).toBe(gm.token);
});

test("reopening the same enable link in an enabled tab reloads the saved marks", async ({ page, gm }) => {
  await open(page, gm);
  await arm(page);
  await page.mouse.click(...Object.values(await center(page, "#target")));
  await confirm(page);
  await waitForMarks(gm, 1);
  await waitIdle(page);
  await expect(badges(page)).toHaveText(["1"]);

  gm.deleteMark("M-1");
  await Promise.all([
    page.waitForResponse(isMarksList(gm)),
    page.evaluate((t) => (location.hash = "#gmark=" + t), gm.token)
  ]);
  await expect(badges(page)).toHaveCount(0);
  expect(page.url()).toBe(`${gm.origin}/index.html`);
  expect(await page.locator("gmark-overlay").count()).toBe(1);
  expect(await overlayState(page)).toBe("idle");
});

test("the enable link works on a page with a cross-origin <base href>", async ({ page, gm }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(gm.url("base.html?x=1", gm.token));
  await expect(button(page)).toBeVisible();
  expect(page.url()).toBe(`${gm.origin}/base.html?x=1`);
  expect(await storedToken(page)).toBe(gm.token);
  expect(errors).toEqual([]);
});

test("an async script mounts", async ({ page, gm }) => {
  await open(page, gm, "async.html");
});

test("a script injected after load mounts", async ({ page, gm }) => {
  await open(page, gm, "injected.html");
});

test("page styles do not restyle the overlay host", async ({ page, gm }) => {
  await open(page, gm);
  await page.addStyleTag({ content: "html > * { display: none !important; margin: 50px !important; }" });
  await expect(button(page)).toBeVisible();
});

// --- mouse ---

test.describe("mouse", () => {
  test("click selects an element and does not reach the page", async ({ page, gm }) => {
    await open(page, gm, "index.html?plan=pro");
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m).toMatchObject({
      id: "M-1",
      kind: "element",
      url: `${gm.origin}/index.html?plan=pro`,
      title: "gmark test page",
      element: {
        selector: "#target",
        tag: "button",
        text: "Choose Pro",
        html: '<button id="target">Choose Pro</button>',
        html_truncated: false,
        rect: { x: 40, y: 40, width: 160, height: 44 }
      },
      viewport: { width: 1280, height: 720, scroll_x: 0, scroll_y: 0 }
    });
    expect(gm.markFile("M-1")).not.toContain(gm.token);
    expect(await page.evaluate(() => window.targetClicks)).toBe(0);
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
    await waitIdle(page);
    await expect(badges(page)).toHaveText(["1"]);
  });

  test("selector walks up with nth-of-type when there is no id", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, ".two")));
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m.element.selector).toBe("body > main > section > button:nth-of-type(2)");
    const found = await page.evaluate((s) => document.querySelector(s).textContent, m.element.selector);
    expect(found).toBe("Second");
  });

  test("long non-ASCII text is cut to 200 code points", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#long")));
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(Array.from(m.element.text).length).toBe(200);
    expect(m.element.text.startsWith("\u00e9\u{1F600}")).toBe(true);
  });

  test("drag draws a box with the innermost elements inside", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await mouseDrag(page, { x: 45, y: 265 }, { x: 250, y: 330 });
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m.kind).toBe("box");
    expect(m.box.rect).toEqual({ x: 45, y: 265, width: 205, height: 65 });
    expect(m.box.elements.map((e) => [e.tag, e.text])).toEqual([
      ["h2", "Pro"],
      ["button", "Choose Pro"]
    ]);
    expect(m.box.elements[1].selector).toBe("#area > button");
    expect(m.box.elements_truncated).toBe(false);
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
  });

  test("a drag back to near the start is a click", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    const c = await center(page, "#target");
    await page.mouse.move(c.x, c.y);
    await page.mouse.down();
    await page.mouse.move(c.x + 40, c.y, { steps: 5 });
    await page.mouse.move(c.x + 3, c.y + 3, { steps: 5 });
    await page.mouse.up();
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m.kind).toBe("element");
    expect(m.element.selector).toBe("#target");
  });

  test("the corner button hides while the pointer is down", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.move(600, 600);
    await page.mouse.down();
    await expect(button(page)).toBeHidden();
    await page.mouse.move(700, 650, { steps: 5 });
    await expect(page.locator(".gmark-drag")).toBeVisible();
    await page.mouse.up();
    await waitDraft(page);
    await expect(button(page)).toBeVisible();
    await expect(page.locator(".gmark-drag")).toBeHidden();
    await confirm(page);
    await waitForMarks(gm, 1);
    await waitIdle(page);
    await expect(button(page)).toBeVisible();
  });

  test("clicking the corner button again cancels, and the page works again", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await expect(button(page)).toBeVisible();
    await button(page).click();
    await waitIdle(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    expect(await page.evaluate(() => window.targetClicks)).toBe(1);
    expect(gm.marks()).toEqual([]);
  });

  test("Escape cancels and the page does not see it", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.keyboard.press("Escape");
    await waitIdle(page);
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
    await page.keyboard.press("a");
    expect(await page.evaluate(() => window.pageEvents)).toEqual(["keydown:a"]);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    expect(await page.evaluate(() => window.targetClicks)).toBe(1);
    expect(gm.marks()).toEqual([]);
  });

  test("numbered marks do not block clicks", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    const c = await center(page, "#target");
    await page.mouse.click(c.x, c.y);
    await confirm(page);
    await waitForMarks(gm, 1);
    await waitIdle(page);
    await expect(badges(page)).toHaveText(["1"]);
    // Only the badge, on the target's top-left corner, takes clicks.
    const box = await page.locator("#target").boundingBox();
    await page.mouse.click(box.x + box.width - 4, box.y + box.height - 4);
    await page.mouse.click(c.x, c.y);
    expect(await page.evaluate(() => window.targetClicks)).toBe(2);
    expect(await overlayState(page)).toBe("idle");
  });

  test("element marks follow their element when the layout changes", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await confirm(page);
    await waitForMarks(gm, 1);
    const outline = page.locator(".gmark-mark");
    await expect.poll(async () => (await outline.boundingBox()).y).toBe(40);
    await page.evaluate(() => (document.getElementById("target").style.top = "300px"));
    await expect.poll(async () => (await outline.boundingBox()).y).toBe(300);
    await page.evaluate(() => window.scrollTo(0, 100));
    await expect.poll(async () => (await outline.boundingBox()).y).toBe(200);
  });

  test("element marks use the selector's current match, else the stored rectangle", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await confirm(page);
    const [mark] = await waitForMarks(gm, 1);
    expect(mark.element.selector).toBe("#target");
    const outline = page.locator(".gmark-mark");
    await expect.poll(async () => (await outline.boundingBox()).y).toBe(40);

    // Selector removed: the outline stays on the stored rectangle, not on the moved element.
    await page.evaluate(() => {
      const el = document.getElementById("target");
      el.removeAttribute("id");
      el.style.top = "300px";
    });
    await page.waitForTimeout(600);
    expect((await outline.boundingBox()).y).toBe(40);

    // Selector reassigned: the outline moves to the element that now matches.
    // The inline top overrides the page's #target rule, which would otherwise put it back at 40.
    await page.evaluate(() => {
      const el = document.querySelector(".plain.two");
      el.style.top = "180px";
      el.setAttribute("id", "target");
    });
    await expect.poll(async () => (await outline.boundingBox()).y).toBe(180);
  });

  test("iframes are refused with a message and nothing is saved", async ({ page, gm }) => {
    await open(page, gm, "iframe.html");
    await arm(page);
    await page.mouse.click(100, 100);
    await expect(message(page)).toHaveText("not supported here");
    await expect(message(page)).toBeVisible();
    expect(await overlayState(page)).toBe("armed");
    await page.waitForTimeout(300);
    expect(gm.marks()).toEqual([]);
    await expect(message(page)).toBeHidden({ timeout: 3000 });
  });
});

// --- touch ---

test.describe("touch", () => {
  test.use(MOBILE);

  test("tap selects an element", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page, true);
    const c = await center(page, "#target");
    await page.touchscreen.tap(c.x, c.y);
    await confirm(page, true);
    const [m] = await waitForMarks(gm, 1);
    expect(m.kind).toBe("element");
    expect(m.element.selector).toBe("#target");
    expect(m.viewport).toMatchObject({ width: 412, height: 915, device_pixel_ratio: 2.625 });
    expect(await page.evaluate(() => window.targetClicks)).toBe(0);
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
  });

  test("drag draws a box", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page, true);
    const t = await touch(page);
    await t.drag({ x: 45, y: 265 }, { x: 250, y: 330 });
    await confirm(page, true);
    const [m] = await waitForMarks(gm, 1);
    expect(m.kind).toBe("box");
    expect(m.box.rect).toEqual({ x: 45, y: 265, width: 205, height: 65 });
    expect(m.box.elements.map((e) => e.tag)).toEqual(["h2", "button"]);
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
  });

  test("a drag inside a nested scroll container draws a box and does not scroll", async ({ page, gm }) => {
    await open(page, gm, "scroll.html");
    await arm(page, true);
    const t = await touch(page);
    await t.drag({ x: 100, y: 280 }, { x: 200, y: 40 });
    await confirm(page, true);
    const [m] = await waitForMarks(gm, 1);
    expect(m.kind).toBe("box");
    expect(m.box.rect).toEqual({ x: 100, y: 40, width: 100, height: 240 });
    const scroll = await page.evaluate(() => [document.getElementById("scroller").scrollTop, window.scrollY]);
    expect(scroll).toEqual([0, 0]);
  });

  test("the corner button hides while the finger is down", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page, true);
    const t = await touch(page);
    await t.start(200, 600);
    await expect(button(page)).toBeHidden();
    await t.end();
    await waitDraft(page);
    await expect(button(page)).toBeVisible();
    await confirm(page, true);
    await waitForMarks(gm, 1);
    await waitIdle(page);
    await expect(button(page)).toBeVisible();
  });

  test("tapping the corner button again cancels", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page, true);
    await button(page).tap();
    await waitIdle(page);
    const c = await center(page, "#target");
    await page.touchscreen.tap(c.x, c.y);
    expect(await page.evaluate(() => window.targetClicks)).toBe(1);
    expect(gm.marks()).toEqual([]);
  });

  test("a second finger is ignored", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page, true);
    const cdp = await page.context().newCDPSession(page);
    const send = (type, touchPoints) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints });
    const c = await center(page, "#target");
    await send("touchStart", [{ x: c.x, y: c.y, id: 1 }]);
    await send("touchStart", [{ x: c.x, y: c.y, id: 1 }, { x: 300, y: 700, id: 2 }]);
    await send("touchMove", [{ x: c.x, y: c.y, id: 1 }, { x: 100, y: 800, id: 2 }]);
    await send("touchEnd", [{ x: c.x, y: c.y, id: 1 }]);
    await send("touchEnd", []);
    await confirm(page, true);
    const [m] = await waitForMarks(gm, 1);
    expect(m.kind).toBe("element");
    expect(m.element.selector).toBe("#target");
  });

  test("numbered marks do not block taps", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page, true);
    const c = await center(page, "#target");
    await page.touchscreen.tap(c.x, c.y);
    await confirm(page, true);
    await waitForMarks(gm, 1);
    await waitIdle(page);
    await expect(badges(page)).toHaveText(["1"]);
    await page.touchscreen.tap(c.x, c.y);
    expect(await page.evaluate(() => window.targetClicks)).toBe(1);
  });
});

// --- drafts (0002 spec §6.1, §6.2, §6.4) ---

test.describe("draft", () => {
  test("a click makes a draft, and nothing is posted until the check", async ({ page, gm }) => {
    const sent = posts(page, gm);
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);

    await expect(draftOutline(page)).toBeVisible();
    expect(await draftOutline(page).boundingBox()).toEqual({ x: 40, y: 40, width: 160, height: 44 });
    expect(await look(draftOutline(page))).toMatchObject({ border: RED, borderStyle: "dashed", text: "" });
    await expect(badges(page)).toHaveCount(0);
    await page.waitForTimeout(500);
    expect(sent).toHaveLength(0);
    expect(gm.marks()).toEqual([]);

    await button(page).click();
    const [m] = await waitForMarks(gm, 1);
    expect(m.element.selector).toBe("#target");
    await waitIdle(page);
    await expect(draftOutline(page)).toBeHidden();
    await expect(badges(page)).toHaveText(["1"]);
    expect(sent).toHaveLength(1);
    expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
  });

  test("a drag makes a draft box", async ({ page, gm }) => {
    const sent = posts(page, gm);
    await open(page, gm);
    await arm(page);
    await mouseDrag(page, { x: 45, y: 265 }, { x: 250, y: 330 });
    await waitDraft(page);
    expect(await draftOutline(page).boundingBox()).toEqual({ x: 45, y: 265, width: 205, height: 65 });
    await page.waitForTimeout(300);
    expect(sent).toHaveLength(0);
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m.box.rect).toEqual({ x: 45, y: 265, width: 205, height: 65 });
  });

  test("cancel and Escape throw the draft away and post nothing", async ({ page, gm }) => {
    const sent = posts(page, gm);
    await open(page, gm);
    const c = await center(page, "#target");

    await arm(page);
    await page.mouse.click(c.x, c.y);
    await waitDraft(page);
    await cancelButton(page).click();
    await waitIdle(page);
    await expect(draftOutline(page)).toBeHidden();
    await expect(cancelButton(page)).toBeHidden();

    await arm(page);
    await mouseDrag(page, { x: 45, y: 265 }, { x: 250, y: 330 });
    await waitDraft(page);
    await page.keyboard.press("Escape");
    await waitIdle(page);
    await expect(draftOutline(page)).toBeHidden();

    await page.waitForTimeout(300);
    expect(sent).toHaveLength(0);
    expect(gm.marks()).toEqual([]);
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
    // The page works again.
    await page.mouse.click(c.x, c.y);
    expect(await page.evaluate(() => window.targetClicks)).toBe(1);
  });

  test("gestures on a draft are ignored and do not reach the page", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);
    await mouseDrag(page, { x: 45, y: 265 }, { x: 250, y: 330 });
    await page.mouse.click(...Object.values(await center(page, ".two")));
    await page.mouse.wheel(0, 300);
    expect(await overlayState(page)).toBe("draft");
    await expect(page.locator(".gmark-drag")).toBeHidden();
    expect(await draftOutline(page).boundingBox()).toEqual({ x: 40, y: 40, width: 160, height: 44 });
    expect(await page.evaluate(() => [window.targetClicks, window.pageEvents, window.scrollY])).toEqual([0, [], 0]);
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m.element.selector).toBe("#target");
  });

  test("an element draft follows its element", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);
    await page.evaluate(() => (document.getElementById("target").style.top = "300px"));
    await expect.poll(async () => (await draftOutline(page).boundingBox()).y).toBe(300);
  });

  test("buttons have the agreed positions and colours", async ({ page, gm }) => {
    const sent = posts(page, gm);
    await open(page, gm);
    expect(await look(button(page))).toMatchObject({ background: WHITE, border: BLUE, color: BLUE, text: "+" });

    // While drawing, the primary action is the filled blue cancel cross.
    await arm(page);
    expect(await look(button(page))).toMatchObject({ background: BLUE, color: WHITE, text: "\u00d7" });
    await expect(cancelButton(page)).toBeHidden();
    await expect(recordButton(page)).toBeHidden();

    // On a draft: blue outline cancel, red outline record, filled blue check.
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);
    expect(await look(cancelButton(page))).toMatchObject({ background: WHITE, border: BLUE, color: BLUE, text: "\u00d7" });
    expect(await look(recordButton(page))).toMatchObject({ background: WHITE, border: RED, dot: RED, text: "" });
    expect(await look(button(page))).toMatchObject({ background: BLUE, border: BLUE, color: WHITE, text: "\u2713" });

    const [l, m, r] = [
      await cancelButton(page).boundingBox(),
      await recordButton(page).boundingBox(),
      await button(page).boundingBox()
    ];
    const vw = page.viewportSize().width;
    expect(l.x).toBe(16);
    expect(m.x + m.width / 2).toBe(vw / 2);
    expect(r.x + r.width).toBe(vw - 16);
    expect(new Set([l.y, m.y, r.y]).size).toBe(1);
    await page.waitForTimeout(300);
    expect(sent).toHaveLength(0);
  });

  test("a rejected save returns to the draft, and the check can be tapped again", async ({ page, gm }) => {
    let reject = true;
    await page.route(`${gm.base}/marks`, (route) => {
      if (route.request().method() !== "POST" || !reject) return route.continue();
      return route.fulfill({
        status: 400,
        contentType: "application/json",
        headers: { "Access-Control-Allow-Origin": gm.origin },
        body: '{"error":"nope"}'
      });
    });
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await confirm(page);
    await expect(message(page)).toHaveText("mark not saved");
    await waitDraft(page);
    await expect(draftOutline(page)).toBeVisible();
    expect(gm.marks()).toEqual([]);

    reject = false;
    await button(page).click();
    const [m] = await waitForMarks(gm, 1);
    expect(m.element.selector).toBe("#target");
    await waitIdle(page);
  });

  test("an unconfirmed save that took effect shows the new mark next to the draft", async ({ page, gm }) => {
    await page.route(`${gm.base}/marks`, async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      const response = await route.fetch();
      return route.fulfill({ response, status: 500 });
    });
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);
    await Promise.all([page.waitForResponse(isMarksList(gm)), button(page).click()]);
    await expect(message(page)).toHaveText(NOT_CONFIRMED);
    expect(gm.marks()).toHaveLength(1);
    await expect(badges(page)).toHaveText(["1"]);
    expect(await overlayState(page)).toBe("draft");
    await expect(draftOutline(page)).toBeVisible();
  });

  test("an unconfirmed save that did not take effect shows no new mark", async ({ page, gm }) => {
    let fail = "500";
    await page.route(`${gm.base}/marks`, (route) => {
      if (route.request().method() !== "POST") return route.continue();
      if (fail === "network") return route.abort();
      return route.fulfill({
        status: 500,
        contentType: "application/json",
        headers: { "Access-Control-Allow-Origin": gm.origin },
        body: '{"error":"disk"}'
      });
    });
    await open(page, gm);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);

    for (fail of ["500", "network"]) {
      await Promise.all([page.waitForResponse(isMarksList(gm)), button(page).click()]);
      await expect(message(page)).toHaveText(NOT_CONFIRMED);
      expect(await overlayState(page)).toBe("draft");
      await expect(draftOutline(page)).toBeVisible();
      await expect(badges(page)).toHaveCount(0);
      expect(gm.marks()).toEqual([]);
    }

    await cancelButton(page).click();
    await waitIdle(page);
    expect(gm.marks()).toEqual([]);
  });

  test.describe("touch", () => {
    test.use(MOBILE);

    test("a tap makes a draft, and tapping the check saves it", async ({ page, gm }) => {
      const sent = posts(page, gm);
      await open(page, gm);
      await arm(page, true);
      await page.touchscreen.tap(...Object.values(await center(page, "#target")));
      await waitDraft(page);
      await expect(draftOutline(page)).toBeVisible();
      await expect(cancelButton(page)).toBeVisible();
      await expect(recordButton(page)).toBeVisible();
      await page.waitForTimeout(300);
      expect(sent).toHaveLength(0);
      await button(page).tap();
      const [m] = await waitForMarks(gm, 1);
      expect(m.element.selector).toBe("#target");
      await waitIdle(page);
      await expect(badges(page)).toHaveText(["1"]);
      expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
    });

    test("a drawn box makes a draft, and tapping cancel posts nothing", async ({ page, gm }) => {
      const sent = posts(page, gm);
      await open(page, gm);
      await arm(page, true);
      const t = await touch(page);
      await t.drag({ x: 45, y: 265 }, { x: 250, y: 330 });
      await waitDraft(page);
      expect(await draftOutline(page).boundingBox()).toEqual({ x: 45, y: 265, width: 205, height: 65 });
      await cancelButton(page).tap();
      await waitIdle(page);
      await page.waitForTimeout(300);
      expect(sent).toHaveLength(0);
      expect(gm.marks()).toEqual([]);
      expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
    });

    test("buttons sit along the bottom edge", async ({ page, gm }) => {
      await open(page, gm);
      await arm(page, true);
      await page.touchscreen.tap(...Object.values(await center(page, "#target")));
      await waitDraft(page);
      const boxes = [
        await cancelButton(page).boundingBox(),
        await recordButton(page).boundingBox(),
        await button(page).boundingBox()
      ];
      expect(boxes.map((b) => b.x + b.width / 2)).toEqual([38, 206, 374]);
      expect(boxes.map((b) => b.y + b.height)).toEqual([899, 899, 899]);
    });
  });
});

// --- voice notes on a draft (0002 spec §6.2, §6.3, §6.4) ---

// trackMedia wraps getUserMedia only to keep the tracks it returns, and
// counts the recorders made; the real APIs still run. With hold, each
// microphone request waits until window.gmRelease() is called.
function trackMedia(page, { hold = false } = {}) {
  return page.addInitScript((hold) => {
    window.gmTracks = [];
    window.gmRecorders = 0;
    const md = navigator.mediaDevices;
    if (!md) return; // not a secure context
    const real = md.getUserMedia.bind(md);
    let release;
    const released = new Promise((r) => (release = r));
    window.gmRelease = release;
    md.getUserMedia = async (c) => {
      if (hold) await released;
      const stream = await real(c);
      window.gmTracks.push(...stream.getTracks());
      return stream;
    };
    const Real = window.MediaRecorder;
    window.MediaRecorder = class extends Real {
      constructor(...args) {
        super(...args);
        window.gmRecorders++;
        window.gmRecorder = this;
      }
    };
  }, hold);
}

const trackStates = (page) => page.evaluate(() => window.gmTracks.map((t) => t.readyState));

// recordNote records for ms milliseconds on the open draft.
async function recordNote(page, ms = 300, tap = false) {
  const before = await page.evaluate(() => window.gmTracks.length);
  if (tap) await recordButton(page).tap();
  else await recordButton(page).click();
  await expect.poll(() => overlayState(page)).toBe("recording");
  await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBeGreaterThan(before);
  await page.waitForTimeout(ms);
  if (tap) await recordButton(page).tap();
  else await recordButton(page).click();
  await waitDraft(page);
}

async function draftOnTarget(page, gm) {
  await open(page, gm);
  await arm(page);
  await page.mouse.click(...Object.values(await center(page, "#target")));
  await waitDraft(page);
}

const voiceSizes = (gm, id) => gm.voiceFiles(id).map((f) => fs.statSync(path.join(gm.dataDir, "marks", id, f)).size);

test.describe("voice notes on a draft", () => {
  test("record shows stop, and check and cancel are disabled while recording and finishing", async ({ page, gm }) => {
    await trackMedia(page);
    // The real stop is delayed, so the finishing state can be seen.
    await page.addInitScript(() => {
      const stop = MediaRecorder.prototype.stop;
      MediaRecorder.prototype.stop = function () {
        setTimeout(() => stop.call(this), 800);
      };
    });
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);

    await recordButton(page).click();
    await expect.poll(() => overlayState(page)).toBe("recording");
    await expect.poll(() => page.evaluate(() => window.gmRecorders)).toBe(1);
    const dot = () => recordButton(page).evaluate((el) => {
      const s = getComputedStyle(el, "::before");
      return { background: s.backgroundColor, radius: s.borderTopLeftRadius, animation: s.animationName };
    });
    expect(await dot()).toEqual({ background: RED, radius: "2px", animation: "none" });
    for (const el of [cancelButton(page), button(page)]) {
      expect(await el.evaluate((e) => getComputedStyle(e).opacity)).toBe("0.5");
    }
    await cancelButton(page).click();
    await button(page).click();
    await page.keyboard.press("Escape");
    expect(await overlayState(page)).toBe("recording");

    await recordButton(page).click();
    expect(await overlayState(page)).toBe("finishing");
    expect((await dot()).animation).toBe("gmark-spin");
    await cancelButton(page).click();
    await button(page).click();
    await recordButton(page).click();
    expect(await overlayState(page)).toBe("finishing");

    await waitDraft(page);
    expect(await trackStates(page)).toEqual(["ended"]);
    expect((await dot()).radius).toBe("50%");
    expect(sent).toHaveLength(0);
    expect(gm.entries()).toEqual([]);

    await button(page).click();
    await waitForMarks(gm, 1);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    expect(sent).toHaveLength(1);
  });

  test("check sends multipart with the recordings in order", async ({ page, gm }) => {
    await trackMedia(page);
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);
    await recordNote(page, 200);
    await recordNote(page, 1500);
    expect(sent).toHaveLength(0);
    expect(gm.entries()).toEqual([]);

    await button(page).click();
    await waitIdle(page);
    await waitForMarks(gm, 1);
    expect(sent).toHaveLength(1);
    expect(sent[0].headers()["content-type"]).toMatch(/^multipart\/form-data; boundary=/);
    const body = sent[0].postDataBuffer().toString("latin1");
    const names = [...body.matchAll(/name="([^"]+)"/g)].map((m) => m[1]);
    expect(names).toEqual(["mark", "voice", "voice"]);
    expect([...body.matchAll(/Content-Type: ([^\r]+)/g)].map((m) => m[1])).toEqual(["application/json", "audio/webm", "audio/webm"]);

    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm", "voice-2.webm"]);
    const [first, second] = voiceSizes(gm, "M-1");
    expect(first).toBeGreaterThan(0);
    expect(second).toBeGreaterThan(first);
    expect(await trackStates(page)).toEqual(["ended", "ended"]);
    await expect(badges(page)).toHaveText(["1"]);
  });

  test("cancel drops the recordings and nothing reaches the server", async ({ page, gm }) => {
    await trackMedia(page);
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);
    await recordNote(page);
    await cancelButton(page).click();
    await waitIdle(page);

    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);
    await recordNote(page);
    await page.keyboard.press("Escape");
    await waitIdle(page);

    await page.waitForTimeout(300);
    expect(sent).toHaveLength(0);
    expect(gm.entries()).toEqual([]);
    expect(await trackStates(page)).toEqual(["ended", "ended"]);
  });

  test("after ten recordings record is disabled", async ({ page, gm }) => {
    test.setTimeout(60000);
    await trackMedia(page);
    await draftOnTarget(page, gm);
    for (let i = 0; i < 10; i++) await recordNote(page, 100);
    await expect(recordButton(page)).toHaveClass(/gmark-full/);
    expect(await recordButton(page).evaluate((e) => getComputedStyle(e).opacity)).toBe("0.5");
    await recordButton(page).click();
    await page.waitForTimeout(300);
    expect(await overlayState(page)).toBe("draft");
    expect(await page.evaluate(() => window.gmRecorders)).toBe(10);

    await button(page).click();
    await waitForMarks(gm, 1);
    expect(gm.voiceFiles("M-1")).toHaveLength(10);
  });

  test("on a page that is not a secure context, record shows why it cannot record", async ({ page, gm }) => {
    const sent = posts(page, gm);
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.goto(gm.insecureUrl("index.html", gm.token))]);
    expect(await page.evaluate(() => window.isSecureContext)).toBe(false);
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitDraft(page);
    await expect(recordButton(page)).toBeVisible();
    await recordButton(page).click();
    await expect(message(page)).toHaveText("recording needs HTTPS or localhost");
    expect(await overlayState(page)).toBe("draft");

    await button(page).click();
    const [m] = await waitForMarks(gm, 1);
    expect(m.url).toBe(`${new URL(gm.insecureUrl()).origin}/index.html`);
    expect(sent[0].headers()["content-type"]).toBe("application/json");
  });

  test("a denied microphone leaves the draft working", async ({ page, gm }) => {
    await page.addInitScript(() => {
      navigator.mediaDevices.getUserMedia = () => Promise.reject(new DOMException("denied", "NotAllowedError"));
    });
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect(message(page)).toHaveText("microphone not available");
    await waitDraft(page);
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(gm.voiceFiles("M-1")).toEqual([]);
  });

  test("a recorder that reports video/webm is sent as audio/webm", async ({ page, gm }) => {
    await trackMedia(page);
    await page.addInitScript(() => {
      Object.defineProperty(MediaRecorder.prototype, "mimeType", { get: () => "video/webm;codecs=vp8,opus" });
    });
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);
    await recordNote(page);
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(sent[0].postDataBuffer().toString("latin1")).toContain("Content-Type: audio/webm\r\n");
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
  });

  test("a recording in an unsupported format is dropped and not sent", async ({ page, gm }) => {
    await trackMedia(page);
    await page.addInitScript(() => {
      Object.defineProperty(MediaRecorder.prototype, "mimeType", { get: () => "audio/x-unknown" });
    });
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);
    await recordNote(page);
    await expect(message(page)).toHaveText("recording format not supported");
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(sent).toHaveLength(1);
    expect(sent[0].headers()["content-type"]).toBe("application/json");
    expect(gm.voiceFiles("M-1")).toEqual([]);
  });

  test("a failed save keeps the recordings", async ({ page, gm }) => {
    await trackMedia(page);
    let reject = true;
    await page.route(`${gm.base}/marks`, (route) => {
      if (route.request().method() !== "POST" || !reject) return route.continue();
      return route.fulfill({
        status: 413,
        contentType: "application/json",
        headers: { "Access-Control-Allow-Origin": gm.origin },
        body: '{"error":"too large"}'
      });
    });
    await draftOnTarget(page, gm);
    await recordNote(page);
    await button(page).click();
    await expect(message(page)).toHaveText("mark not saved");
    await waitDraft(page);
    expect(gm.entries()).toEqual([]);

    reject = false;
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
  });

  test("an unconfirmed save that took effect shows the new mark with its voice note", async ({ page, gm }) => {
    await trackMedia(page);
    await page.route(`${gm.base}/marks`, async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      const response = await route.fetch();
      return route.fulfill({ response, status: 500 });
    });
    await draftOnTarget(page, gm);
    await recordNote(page);
    await Promise.all([page.waitForResponse(isMarksList(gm)), button(page).click()]);
    await expect(message(page)).toHaveText(NOT_CONFIRMED);
    await expect(badges(page)).toHaveText(["1"]);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    expect(await overlayState(page)).toBe("draft");
    await expect(draftOutline(page)).toBeVisible();
  });

  test("an unconfirmed save that did not take effect keeps the draft and its recording", async ({ page, gm }) => {
    await trackMedia(page);
    let fail = true;
    await page.route(`${gm.base}/marks`, (route) => {
      if (route.request().method() !== "POST" || !fail) return route.continue();
      return route.fulfill({
        status: 500,
        contentType: "application/json",
        headers: { "Access-Control-Allow-Origin": gm.origin },
        body: '{"error":"disk"}'
      });
    });
    await draftOnTarget(page, gm);
    await recordNote(page);
    await Promise.all([page.waitForResponse(isMarksList(gm)), button(page).click()]);
    await expect(message(page)).toHaveText(NOT_CONFIRMED);
    await expect(badges(page)).toHaveCount(0);
    expect(await overlayState(page)).toBe("draft");
    expect(gm.entries()).toEqual([]);

    fail = false;
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
  });

  test("a 401 while recording turns the overlay off and stops the microphone", async ({ page, gm }) => {
    await trackMedia(page);
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect.poll(() => page.evaluate(() => window.gmRecorders)).toBe(1);
    const old = gm.token;
    gm.rotate();
    // Reopening the enable link reloads the marks, which now gets a 401.
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.evaluate((t) => (location.hash = "#gmark=" + t), old)]);
    await expect.poll(() => overlayState(page)).toBe("none");
    expect(await trackStates(page)).toEqual(["ended"]);
    await page.waitForTimeout(300);
    expect(sent).toHaveLength(0);
    expect(gm.entries()).toEqual([]);
  });

  test("a microphone request answered after the overlay turned off starts no recording", async ({ page, gm }) => {
    await trackMedia(page, { hold: true });
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect.poll(() => overlayState(page)).toBe("recording");
    const old = gm.token;
    gm.rotate();
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.evaluate((t) => (location.hash = "#gmark=" + t), old)]);
    await expect.poll(() => overlayState(page)).toBe("none");

    await page.evaluate(() => window.gmRelease());
    await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBe(1);
    await expect.poll(() => trackStates(page)).toEqual(["ended"]);
    expect(await page.evaluate(() => window.gmRecorders)).toBe(0);
  });

  test("stop before the microphone is granted keeps nothing", async ({ page, gm }) => {
    await trackMedia(page, { hold: true });
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect.poll(() => overlayState(page)).toBe("recording");
    await recordButton(page).click();
    await waitDraft(page);
    await page.evaluate(() => window.gmRelease());
    await expect.poll(() => trackStates(page)).toEqual(["ended"]);
    expect(await page.evaluate(() => window.gmRecorders)).toBe(0);
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(gm.voiceFiles("M-1")).toEqual([]);
  });

  test("a recorder error keeps the audio it still delivers", async ({ page, gm }) => {
    await trackMedia(page);
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect.poll(() => page.evaluate(() => window.gmRecorders)).toBe(1);
    await page.waitForTimeout(500);
    // A failing recorder is inactive when its error fires; its last data and
    // its stop event follow.
    await page.evaluate(() => {
      const r = window.gmRecorder;
      r.stop();
      r.dispatchEvent(new Event("error"));
    });
    await waitDraft(page);
    expect(await trackStates(page)).toEqual(["ended"]);
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    expect(voiceSizes(gm, "M-1")[0]).toBeGreaterThan(0);
  });

  for (const phase of ["recording", "finishing"]) {
    test(`pagehide while ${phase} leaves a usable draft when the page is shown again`, async ({ page, gm }) => {
      await trackMedia(page);
      // The first stop is held back, so the finishing state lasts.
      await page.addInitScript(() => {
        const stop = MediaRecorder.prototype.stop;
        let first = true;
        MediaRecorder.prototype.stop = function () {
          if (!first) return stop.call(this);
          first = false;
          setTimeout(() => stop.call(this), 800);
        };
      });
      const sent = posts(page, gm);
      await draftOnTarget(page, gm);
      await recordButton(page).click();
      await expect.poll(() => page.evaluate(() => window.gmRecorders)).toBe(1);
      await page.waitForTimeout(300);
      if (phase === "finishing") {
        await recordButton(page).click();
        expect(await overlayState(page)).toBe("finishing");
      }
      // What the browser sends when the page goes into, and comes back from,
      // the back-forward cache.
      await page.evaluate(() => {
        window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true }));
        window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }));
      });
      expect(await overlayState(page)).toBe("draft");
      expect(await trackStates(page)).toEqual(["ended"]);
      await page.waitForTimeout(1000);
      expect(await overlayState(page)).toBe("draft");
      expect(sent).toHaveLength(0);

      await recordNote(page);
      await button(page).click();
      await waitForMarks(gm, 1);
      expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    });
  }

  test("pagehide while saving ignores the save's result and leaves the draft unconfirmed", async ({ page, gm }) => {
    await trackMedia(page);
    let release;
    const released = new Promise((r) => (release = r));
    let answered;
    const answer = new Promise((r) => (answered = r));
    await page.route(`${gm.base}/marks`, async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      await released;
      const response = await route.fetch();
      await route.fulfill({ response });
      answered(response.status());
    });
    await draftOnTarget(page, gm);
    await recordNote(page);
    await button(page).click();
    expect(await overlayState(page)).toBe("saving");

    await page.evaluate(() => {
      window.dispatchEvent(new PageTransitionEvent("pagehide", { persisted: true }));
      window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }));
    });
    expect(await overlayState(page)).toBe("draft");
    await expect(message(page)).toHaveText(NOT_CONFIRMED);

    release();
    expect(await answer).toBe(201);
    await waitForMarks(gm, 1);
    await page.waitForTimeout(300);
    expect(await overlayState(page)).toBe("draft");
    await expect(draftOutline(page)).toBeVisible();
    await expect(message(page)).toHaveText(NOT_CONFIRMED);
    await expect(badges(page)).toHaveCount(0);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
  });

  test("a recording over 50 MiB is dropped in the browser and the draft still works", async ({ page, gm }) => {
    await trackMedia(page);
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect.poll(() => page.evaluate(() => window.gmRecorders)).toBe(1);
    await expect.poll(() => page.evaluate(() => window.gmRecorder.state)).toBe("recording");
    // The recorder hands over 50 MiB at once; its own data follows on stop.
    await page.evaluate(() => {
      const big = new Blob([new Uint8Array(50 * 1024 * 1024)], { type: "audio/webm" });
      window.gmRecorder.dispatchEvent(new BlobEvent("dataavailable", { data: big }));
    });
    await page.waitForTimeout(200);
    await recordButton(page).click();
    await waitDraft(page);
    await expect(message(page)).toHaveText("voice note too long");
    expect(await trackStates(page)).toEqual(["ended"]);
    expect(sent).toHaveLength(0);

    await recordNote(page);
    await button(page).click();
    await waitForMarks(gm, 1);
    expect(sent).toHaveLength(1);
    expect(sent[0].postDataBuffer().length).toBeLessThan(1024 * 1024);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
  });

  test.describe("touch", () => {
    test.use(MOBILE);

    test("tap record, tap stop, and tap the check saves the mark with its voice note", async ({ page, gm }) => {
      await trackMedia(page);
      const sent = posts(page, gm);
      await open(page, gm);
      await arm(page, true);
      await page.touchscreen.tap(...Object.values(await center(page, "#target")));
      await waitDraft(page);
      await recordNote(page, 300, true);
      expect(sent).toHaveLength(0);
      await button(page).tap();
      await waitForMarks(gm, 1);
      await waitIdle(page);
      expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
      expect(await trackStates(page)).toEqual(["ended"]);
      expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
    });
  });
});

// --- the saved-mark menu (0002 spec §6.5, §6.6, §6.9) ---

const VOICE_NOT_CONFIRMED = "voice note not confirmed; check the list before recording again";
const panel = (page) => page.locator(".gmark-panel");
const menuRecord = (page) => page.locator(".gmark-mrecord");
const bin = (page) => page.locator(".gmark-bin");
const closeButton = (page) => page.locator(".gmark-close");
const plays = (page) => page.locator(".gmark-play");

// savedMark saves a mark on #target and clears what the page has seen.
async function savedMark(page, gm, tap = false) {
  await open(page, gm);
  await arm(page, tap);
  const c = await center(page, "#target");
  if (tap) await page.touchscreen.tap(c.x, c.y);
  else await page.mouse.click(c.x, c.y);
  await confirm(page, tap);
  await waitForMarks(gm, 1);
  await waitIdle(page);
  await expect(badges(page)).toHaveText(["1"]);
  await page.evaluate(() => {
    window.pageEvents = [];
    window.targetClicks = 0;
  });
}

async function openMenu(page, tap = false, n = 0) {
  if (tap) await badges(page).nth(n).tap();
  else await badges(page).nth(n).click();
  await expect.poll(() => overlayState(page)).toBe("menu");
}

// recordInMenu records for ms milliseconds in the open menu, then stops,
// which uploads the note.
async function recordInMenu(page, ms = 300, tap = false) {
  const before = await page.evaluate(() => window.gmTracks.length);
  if (tap) await menuRecord(page).tap();
  else await menuRecord(page).click();
  await expect.poll(() => overlayState(page)).toBe("menu-recording");
  await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBeGreaterThan(before);
  await page.waitForTimeout(ms);
  if (tap) await menuRecord(page).tap();
  else await menuRecord(page).click();
}

// fail500 answers method requests to path with a 500. With forward, the
// request first reaches the gmark server and takes effect.
function fail500(page, gm, path, method, forward) {
  return page.route(gm.base + path, async (route) => {
    if (route.request().method() !== method) return route.continue();
    if (forward) {
      const response = await route.fetch();
      return route.fulfill({ response, status: 500 });
    }
    return route.fulfill({
      status: 500,
      contentType: "application/json",
      headers: { "Access-Control-Allow-Origin": gm.origin },
      body: '{"error":"disk"}'
    });
  });
}

// holdReloadAfterSave lets the page's first GET /marks through, then reads
// the server's answer to the second one (the reload after a save) at once
// but holds it back until release is called. held resolves once it is held.
function holdReloadAfterSave(page, gm) {
  let release;
  let onHeld;
  const released = new Promise((resolve) => (release = resolve));
  const held = new Promise((resolve) => (onHeld = resolve));
  let lists = 0;
  const route = page.route(
    (url) => url.href.startsWith(`${gm.base}/marks?`),
    async (r) => {
      if (r.request().method() !== "GET" || ++lists !== 2) return r.continue();
      const response = await r.fetch();
      onHeld();
      await released;
      await r.fulfill({ response }).catch(() => {});
    }
  );
  return route.then(() => ({ held, release }));
}

// writePreview writes preview-<k>.json into a mark's folder, as an agent's
// proposal would be stored.
function writePreview(gm, id, k, order, summary) {
  const folder = path.join(gm.dataDir, "marks", id);
  fs.mkdirSync(folder, { recursive: true });
  const preview = { schema_version: 1, number: k, order, created_at: "2026-12-23T10:00:00Z", summary, css: "", script: "" };
  fs.writeFileSync(path.join(folder, `preview-${k}.json`), JSON.stringify(preview));
}

test.describe("saved-mark menu", () => {
  test("the menu lists the agent's proposals by number, as text", async ({ page, gm }) => {
    await savedMark(page, gm);
    writePreview(gm, "M-1", 2, 5, "Make it <b>red</b>");
    writePreview(gm, "M-1", 1, 3, "Make the Choose Pro button green");
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await openMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveText([
      "1. Make the Choose Pro button green",
      "2. Make it <b>red</b>"
    ]);
    expect(await panel(page).locator("b").count()).toBe(0);
    await expect(panel(page)).toContainText("No voice notes");
  });

  test("a reload sent before a voice note upload does not hide the new note", async ({ page, gm }) => {
    await trackMedia(page);
    const hold = await holdReloadAfterSave(page, gm);
    await savedMark(page, gm);
    await hold.held;
    await openMenu(page);
    await recordInMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveText(["Voice note 1"]);
    await Promise.all([page.waitForResponse(isMarksList(gm)), hold.release()]);
    await page.waitForTimeout(200);
    await expect(panel(page).locator(".gmark-list li")).toHaveText(["Voice note 1"]);
    expect(await overlayState(page)).toBe("menu");
  });

  test("a reload sent before a delete does not bring the mark back", async ({ page, gm }) => {
    const hold = await holdReloadAfterSave(page, gm);
    await savedMark(page, gm);
    await hold.held;
    await openMenu(page);
    await bin(page).click();
    await bin(page).click();
    await waitIdle(page);
    await expect(badges(page)).toHaveCount(0);
    expect(gm.marks()).toEqual([]);
    await Promise.all([page.waitForResponse(isMarksList(gm)), hold.release()]);
    await page.waitForTimeout(200);
    await expect(badges(page)).toHaveCount(0);
  });

  test("a badge click opens the menu and the page does not see it", async ({ page, gm }) => {
    await savedMark(page, gm);
    await openMenu(page);
    expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
    await expect(panel(page)).toBeVisible();
    await expect(panel(page).locator(".gmark-title")).toHaveText("M-1");
    await expect(panel(page)).toContainText("No voice notes");
    await expect(panel(page)).toContainText("No previews");
    await expect(button(page)).toBeHidden();

    // The page stays usable outside the panel.
    await page.mouse.click(...Object.values(await center(page, "#target")));
    expect(await page.evaluate(() => window.targetClicks)).toBe(1);
    expect(await overlayState(page)).toBe("menu");

    await closeButton(page).click();
    await waitIdle(page);
    await expect(panel(page)).toBeHidden();
    await expect(button(page)).toBeVisible();
  });

  test("the badge has a 32-pixel tap area and keeps its visible size", async ({ page, gm }) => {
    await savedMark(page, gm);
    const hit = await badges(page).boundingBox();
    const shown = await page.locator(".gmark-badge-label").boundingBox();
    expect(hit.width).toBeGreaterThanOrEqual(32);
    expect(hit.height).toBeGreaterThanOrEqual(32);
    // The visible badge sits on the target's top-left corner.
    expect(shown).toMatchObject({ x: 40, y: 40, height: 18 });
    expect(await page.locator(".gmark-badge-label").evaluate((e) => getComputedStyle(e).backgroundColor)).toBe(RED);
    // A click on the edge of the tap area, off the visible badge, still opens the menu.
    await page.mouse.click(hit.x + 1, hit.y + 1);
    await expect.poll(() => overlayState(page)).toBe("menu");
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
  });

  test("drawing over a badge while armed makes a draft, not a menu", async ({ page, gm }) => {
    await savedMark(page, gm);
    await arm(page);
    const badge = await badges(page).boundingBox();
    await mouseDrag(page, { x: badge.x + 10, y: badge.y + 10 }, { x: 250, y: 150 });
    await waitDraft(page);
    await expect(panel(page)).toBeHidden();
    await button(page).click();
    const saved = await waitForMarks(gm, 2);
    expect(saved[1].kind).toBe("box");
  });

  test("the menu opens away from the badge", async ({ page, gm }) => {
    await savedMark(page, gm);
    const height = page.viewportSize().height;
    await openMenu(page);
    let box = await panel(page).boundingBox();
    expect(box.y + box.height).toBe(height - 8);
    expect(box.x).toBe(8);
    expect(box.width).toBe(page.viewportSize().width - 16);
    await page.keyboard.press("Escape");
    await waitIdle(page);

    await arm(page);
    await mouseDrag(page, { x: 600, y: height - 100 }, { x: 700, y: height - 40 });
    await confirm(page);
    await waitForMarks(gm, 2);
    await waitIdle(page);
    await openMenu(page, false, 1);
    await expect(panel(page).locator(".gmark-title")).toHaveText("M-2");
    box = await panel(page).boundingBox();
    expect(box.y).toBe(8);

    // The badge's current position counts, not the stored one.
    await page.keyboard.press("Escape");
    await waitIdle(page);
    await page.evaluate(() => (document.getElementById("target").style.top = "500px"));
    await page.waitForTimeout(400);
    await openMenu(page, false, 0);
    expect((await panel(page).boundingBox()).y).toBe(8);
  });

  test("close and Escape close the menu, and the page does not see Escape", async ({ page, gm }) => {
    await savedMark(page, gm);
    await openMenu(page);
    await page.keyboard.press("Escape");
    await waitIdle(page);
    await openMenu(page);
    await closeButton(page).click();
    await waitIdle(page);
    expect(await page.evaluate(() => window.pageEvents)).toEqual([]);
    // Escape in idle reaches the page again.
    await page.keyboard.press("Escape");
    expect(await page.evaluate(() => window.pageEvents)).toEqual(["keydown:Escape"]);
  });

  test("record uploads a voice note and the list updates", async ({ page, gm }) => {
    await trackMedia(page);
    await savedMark(page, gm);
    await openMenu(page);
    const uploads = [];
    page.on("request", (r) => r.method() === "POST" && r.url() === `${gm.base}/marks/M-1/voice` && uploads.push(r));

    await menuRecord(page).click();
    await expect.poll(() => overlayState(page)).toBe("menu-recording");
    for (const el of [bin(page), closeButton(page)]) {
      expect(await el.evaluate((e) => getComputedStyle(e).opacity)).toBe("0.5");
    }
    await closeButton(page).click();
    await bin(page).click();
    await page.keyboard.press("Escape");
    expect(await overlayState(page)).toBe("menu-recording");
    await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBe(1);
    await page.waitForTimeout(300);
    await menuRecord(page).click();

    await expect(panel(page).locator(".gmark-list li")).toHaveText(["Voice note 1"]);
    await expect.poll(() => overlayState(page)).toBe("menu");
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    expect(uploads).toHaveLength(1);
    expect(uploads[0].headers()["content-type"]).toBe("audio/webm");
    expect(await uploads[0].headerValue("x-gmark-token")).toBe(gm.token);
    expect(await trackStates(page)).toEqual(["ended"]);

    await recordInMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveText(["Voice note 1", "Voice note 2"]);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm", "voice-2.webm"]);
    expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
  });

  test("play fetches the note with the token and plays it outside the page", async ({ page, gm }) => {
    await trackMedia(page);
    // Records what is played; the real element still loads the audio.
    await page.addInitScript(() => {
      window.gmPlayed = [];
      window.gmPaused = 0;
      HTMLMediaElement.prototype.play = function () {
        window.gmPlayed.push(this.src);
        return Promise.resolve();
      };
      HTMLMediaElement.prototype.pause = function () {
        window.gmPaused++;
      };
    });
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);
    await expect(plays(page)).toHaveCount(1);
    await expect(plays(page)).toHaveText("\u25b6");

    const [res] = await Promise.all([
      page.waitForResponse((r) => r.url() === `${gm.base}/marks/M-1/voice/1` && r.request().method() === "GET"),
      plays(page).click()
    ]);
    expect(res.status()).toBe(200);
    expect(res.headers()["content-type"]).toBe("audio/webm");
    expect(await res.request().headerValue("x-gmark-token")).toBe(gm.token);
    await expect.poll(() => page.evaluate(() => window.gmPlayed.length)).toBe(1);
    expect(await page.evaluate(() => window.gmPlayed[0])).toMatch(/^blob:/);
    await expect(plays(page)).toHaveText("\u25a0");
    expect(await page.evaluate(() => document.querySelectorAll("audio").length)).toBe(0);

    await plays(page).click();
    await expect(plays(page)).toHaveText("\u25b6");
    expect(await page.evaluate(() => window.gmPaused)).toBe(1);

    // Closing the menu stops a note that is playing.
    await plays(page).click();
    await expect(plays(page)).toHaveText("\u25a0");
    await expect.poll(() => page.evaluate(() => window.gmPlayed.length)).toBe(2);
    await page.keyboard.press("Escape");
    await waitIdle(page);
    expect(await page.evaluate(() => window.gmPaused)).toBe(2);
  });

  test("a 413 on upload shows 'voice note not saved'", async ({ page, gm }) => {
    await trackMedia(page);
    await page.route(`${gm.base}/marks/M-1/voice`, (route) => {
      if (route.request().method() !== "POST") return route.continue();
      return route.fulfill({
        status: 413,
        contentType: "application/json",
        headers: { "Access-Control-Allow-Origin": gm.origin },
        body: '{"error":"voice note is larger than 50 MiB"}'
      });
    });
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);
    await expect(message(page)).toHaveText("voice note not saved");
    await expect.poll(() => overlayState(page)).toBe("menu");
    await expect(panel(page)).toContainText("No voice notes");
    expect(gm.voiceFiles("M-1")).toEqual([]);
  });

  test("a voice note for a mark deleted meanwhile removes the mark and closes the menu", async ({ page, gm }) => {
    await trackMedia(page);
    await savedMark(page, gm);
    await openMenu(page);
    await menuRecord(page).click();
    await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBe(1);
    gm.deleteMark("M-1");
    await menuRecord(page).click();
    await waitIdle(page);
    await expect(badges(page)).toHaveCount(0);
    await expect(panel(page)).toBeHidden();
  });

  test("the bin needs two taps, and the mark is gone after a reload too", async ({ page, gm }) => {
    await trackMedia(page);
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveText(["Voice note 1"]);

    await bin(page).click();
    await expect(bin(page)).toHaveText("delete M-1?");
    expect(await bin(page).evaluate((e) => getComputedStyle(e).backgroundColor)).toBe(RED);
    // Any other tap takes the first one back.
    await panel(page).locator(".gmark-title").click();
    await expect(bin(page)).not.toHaveText("delete M-1?");
    await bin(page).click();
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await expect(bin(page)).not.toHaveText("delete M-1?");
    expect(gm.marks()).toHaveLength(1);

    const deletes = [];
    page.on("request", (r) => r.method() === "DELETE" && deletes.push(r));
    await bin(page).click();
    await bin(page).click();
    await waitIdle(page);
    await expect(badges(page)).toHaveCount(0);
    expect(deletes.map((r) => r.url())).toEqual([`${gm.base}/marks/M-1`]);
    expect(await deletes[0].headerValue("x-gmark-token")).toBe(gm.token);
    expect(gm.marks()).toEqual([]);
    expect(gm.entries()).toEqual([".highest"]);

    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await expect(button(page)).toBeVisible();
    await expect(badges(page)).toHaveCount(0);
  });

  test.describe("unconfirmed results", () => {
    test("a voice note upload that took effect shows the new note", async ({ page, gm }) => {
      await trackMedia(page);
      await fail500(page, gm, "/marks/M-1/voice", "POST", true);
      await savedMark(page, gm);
      await openMenu(page);
      await Promise.all([page.waitForResponse(isMarksList(gm)), recordInMenu(page)]);
      await expect(message(page)).toHaveText(VOICE_NOT_CONFIRMED);
      await expect(panel(page).locator(".gmark-list li")).toHaveText(["Voice note 1"]);
      expect(await overlayState(page)).toBe("menu");
      expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    });

    test("a voice note upload that did not take effect leaves the list unchanged", async ({ page, gm }) => {
      await trackMedia(page);
      await fail500(page, gm, "/marks/M-1/voice", "POST", false);
      await savedMark(page, gm);
      await openMenu(page);
      await Promise.all([page.waitForResponse(isMarksList(gm)), recordInMenu(page)]);
      await expect(message(page)).toHaveText(VOICE_NOT_CONFIRMED);
      await expect(panel(page)).toContainText("No voice notes");
      expect(await overlayState(page)).toBe("menu");
      expect(gm.voiceFiles("M-1")).toEqual([]);
    });

    test("a delete that took effect removes the mark and closes the menu", async ({ page, gm }) => {
      await fail500(page, gm, "/marks/M-1", "DELETE", true);
      await savedMark(page, gm);
      await openMenu(page);
      await bin(page).click();
      await Promise.all([page.waitForResponse(isMarksList(gm)), bin(page).click()]);
      await expect(message(page)).toHaveText("delete not confirmed");
      await waitIdle(page);
      await expect(badges(page)).toHaveCount(0);
      expect(gm.marks()).toEqual([]);
    });

    test("a delete that did not take effect keeps the menu open", async ({ page, gm }) => {
      await fail500(page, gm, "/marks/M-1", "DELETE", false);
      await savedMark(page, gm);
      await openMenu(page);
      await bin(page).click();
      await Promise.all([page.waitForResponse(isMarksList(gm)), bin(page).click()]);
      await expect(message(page)).toHaveText("delete not confirmed");
      expect(await overlayState(page)).toBe("menu");
      await expect(panel(page).locator(".gmark-title")).toHaveText("M-1");
      await expect(badges(page)).toHaveText(["1"]);
      await expect(bin(page)).not.toHaveText("delete M-1?");
      expect(gm.marks()).toHaveLength(1);
    });
  });

  test.describe("touch", () => {
    test.use(MOBILE);

    test("tap the badge, record a note, and delete the mark", async ({ page, gm }) => {
      await trackMedia(page);
      await savedMark(page, gm, true);
      await openMenu(page, true);
      expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
      const box = await panel(page).boundingBox();
      expect(box.y + box.height).toBe(915 - 8);

      await recordInMenu(page, 300, true);
      await expect(panel(page).locator(".gmark-list li")).toHaveText(["Voice note 1"]);
      expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);

      await bin(page).tap();
      await bin(page).tap();
      await waitIdle(page);
      await expect(badges(page)).toHaveCount(0);
      expect(gm.marks()).toEqual([]);
      expect(gm.entries()).toEqual([".highest"]);
      expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
    });

    test("taps elsewhere on a mark still reach the page", async ({ page, gm }) => {
      await savedMark(page, gm, true);
      const c = await center(page, "#target");
      await page.touchscreen.tap(c.x, c.y);
      expect(await page.evaluate(() => window.targetClicks)).toBe(1);
      expect(await overlayState(page)).toBe("idle");
    });
  });

  test.describe("without a required token", () => {
    test.use({ gmConfig: { require_token: false } });

    test("the menu records, plays, and deletes without a token", async ({ page, gm }) => {
      await trackMedia(page);
      const requests = [];
      page.on("request", (r) => r.url().startsWith(`${gm.base}/marks/`) && r.method() !== "OPTIONS" && requests.push(r));
      await page.addInitScript(() => {
        HTMLMediaElement.prototype.play = () => Promise.resolve();
      });
      await open(page, gm, "index.html", "");
      await arm(page);
      await page.mouse.click(...Object.values(await center(page, "#target")));
      await confirm(page);
      await waitForMarks(gm, 1);
      await waitIdle(page);
      await openMenu(page);
      await recordInMenu(page);
      await expect(plays(page)).toHaveCount(1);
      await plays(page).click();
      await expect(plays(page)).toHaveText("\u25a0");
      await bin(page).click();
      await bin(page).click();
      await waitIdle(page);
      expect(gm.marks()).toEqual([]);
      await expect.poll(() => requests.map((r) => r.method())).toEqual(["POST", "GET", "DELETE"]);
      for (const r of requests) expect(await r.headerValue("x-gmark-token")).toBeNull();
    });
  });
});

// --- server requests ---

test("requests carry X-Gmark-Token and never put the token in a URL", async ({ page, gm }) => {
  const requests = [];
  page.on("request", (r) => requests.push(r));
  await open(page, gm);
  await arm(page);
  await page.mouse.click(...Object.values(await center(page, "#target")));
  await confirm(page);
  await waitForMarks(gm, 1);
  await waitIdle(page);

  // The load, the save, and the reload after saving.
  const toMarks = () => requests.filter((r) => r.url().startsWith(`${gm.base}/marks`) && r.method() !== "OPTIONS");
  await expect.poll(() => toMarks().map((r) => r.method()).sort()).toEqual(["GET", "GET", "POST"]);
  for (const r of toMarks()) {
    expect(await r.headerValue("x-gmark-token")).toBe(gm.token);
  }
  for (const r of requests) {
    if (!r.isNavigationRequest()) expect(r.url()).not.toContain(gm.token);
  }
  expect(page.url()).not.toContain(gm.token);
});

test("a 401 turns the overlay off and clears the stored token", async ({ page, gm }) => {
  await open(page, gm);
  gm.rotate();
  await arm(page);
  await page.mouse.click(...Object.values(await center(page, "#target")));
  await confirm(page);
  await expect(page.locator("gmark-overlay")).toHaveCount(0);
  expect(await storedToken(page)).toBeNull();
  expect(gm.marks()).toEqual([]);
  // Off means the page works normally.
  await page.mouse.click(...Object.values(await center(page, "#target")));
  expect(await page.evaluate(() => window.targetClicks)).toBe(1);
});

test("an old stored token is rejected on load and the overlay turns off", async ({ page, gm }) => {
  await open(page, gm);
  gm.rotate();
  await page.reload();
  await expect(page.locator("gmark-overlay")).toHaveCount(0);
  expect(await storedToken(page)).toBeNull();
});

test("a late 401 in one tab does not clear a newer token from another tab", async ({ context, gm }) => {
  const a = await context.newPage();
  await open(a, gm);
  const newToken = gm.rotate();
  const b = await context.newPage();
  await open(b, gm, "index.html", newToken);
  expect(await storedToken(a)).toBe(newToken);

  await arm(a);
  await a.mouse.click(...Object.values(await center(a, "#target")));
  await confirm(a);
  // Tab A switches to the newer stored token instead of turning off.
  await waitIdle(a);
  expect(await storedToken(a)).toBe(newToken);
  await expect(button(a)).toBeVisible();
  expect(gm.marks()).toEqual([]);

  await arm(a);
  await a.mouse.click(...Object.values(await center(a, "#target")));
  await confirm(a);
  await waitForMarks(gm, 1);
  await waitIdle(a);
  await expect(badges(a)).toHaveText(["1"]);
});

test("a stale 401 for a replaced token in the same tab is ignored", async ({ page, gm }) => {
  // Hold the first marks request, sent with the old token, until after the
  // tab has switched to a new token.
  let release, arrived;
  const held = new Promise((r) => (arrived = r));
  let first = true;
  await page.route(
    (url) => url.href.startsWith(`${gm.base}/marks?`),
    async (route) => {
      if (!first) return route.continue();
      first = false;
      await new Promise((r) => {
        release = r;
        arrived();
      });
      await route.continue();
    }
  );
  await page.goto(gm.url("index.html", gm.token));
  await held;

  const newToken = gm.rotate();
  await Promise.all([
    page.waitForResponse((r) => isMarksList(gm)(r) && r.status() === 200),
    page.evaluate((t) => (location.hash = "#gmark=" + t), newToken)
  ]);
  const late = page.waitForResponse((r) => isMarksList(gm)(r) && r.status() === 401);
  release();
  await late;
  await page.waitForTimeout(200);
  expect(await storedToken(page)).toBe(newToken);
  await expect(button(page)).toBeVisible();
});

test("a deleted mark disappears after reload", async ({ page, gm }) => {
  await open(page, gm);
  await arm(page);
  await page.mouse.click(...Object.values(await center(page, "#target")));
  await confirm(page);
  await waitForMarks(gm, 1);
  await waitIdle(page);
  await arm(page);
  await mouseDrag(page, { x: 45, y: 265 }, { x: 250, y: 330 });
  await confirm(page);
  await waitForMarks(gm, 2);
  await waitIdle(page);
  await expect(badges(page)).toHaveText(["1", "2"]);

  await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
  await expect(badges(page)).toHaveText(["1", "2"]);

  gm.deleteMark("M-1");
  await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
  await expect(badges(page)).toHaveText(["2"]);
});

test("marks saved on a page with a fragment are shown on the page without it", async ({ page, gm }) => {
  await open(page, gm);
  await page.evaluate(() => (location.hash = "#faq"));
  await arm(page);
  await page.mouse.click(...Object.values(await center(page, "#target")));
  await confirm(page);
  const [m] = await waitForMarks(gm, 1);
  expect(m.url).toBe(`${gm.origin}/index.html`);
});

// --- "require_token": false ---

test.describe("without a required token", () => {
  test.use({ gmConfig: { require_token: false } });

  test("the overlay turns on without the enable link and sends no token", async ({ page, gm }) => {
    const requests = [];
    page.on("request", (r) => r.url().startsWith(`${gm.base}/marks`) && r.method() !== "OPTIONS" && requests.push(r));
    await open(page, gm, "index.html", "");
    expect(await storedToken(page)).toBeNull();
    expect(await overlayState(page)).toBe("idle");

    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m.element.selector).toBe("#target");
    await waitIdle(page);
    await expect(badges(page)).toHaveText(["1"]);

    await expect.poll(() => requests.map((r) => r.method()).sort()).toEqual(["GET", "GET", "POST"]);
    for (const r of requests) {
      expect(await r.headerValue("x-gmark-token")).toBeNull();
    }
    expect(await page.evaluate(() => window.targetClicks)).toBe(0);
  });

  test("an old stored token is ignored and kept", async ({ page, gm }) => {
    const old = gm.rotate();
    gm.rotate();
    await page.addInitScript((t) => localStorage.setItem("gmark.token", t), old);
    await open(page, gm, "index.html", "");
    await arm(page);
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await confirm(page);
    await waitForMarks(gm, 1);
    await waitIdle(page);
    await expect(page.locator("gmark-overlay")).toHaveCount(1);
    expect(await storedToken(page)).toBe(old);
  });

  test("an enable link is still taken out of the address bar", async ({ page, gm }) => {
    await open(page, gm, "index.html?plan=pro", gm.token);
    expect(page.url()).toBe(`${gm.origin}/index.html?plan=pro`);
    expect(await overlayState(page)).toBe("idle");
  });

  test.describe("touch", () => {
    test.use(MOBILE);

    test("tap selects an element", async ({ page, gm }) => {
      await open(page, gm, "index.html", "");
      await arm(page, true);
      const c = await center(page, "#target");
      await page.touchscreen.tap(c.x, c.y);
      await confirm(page, true);
      const [m] = await waitForMarks(gm, 1);
      expect(m.element.selector).toBe("#target");
      expect(await page.evaluate(() => window.targetClicks)).toBe(0);
    });
  });
});
