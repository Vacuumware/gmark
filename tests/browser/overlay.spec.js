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

// setVisible makes the page report itself visible or hidden, as when its tab
// is in the background, and tells listeners. Polling runs only while it is
// visible.
function setVisible(page, visible) {
  return page.evaluate((v) => {
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => (v ? "visible" : "hidden") });
    document.dispatchEvent(new Event("visibilitychange"));
  }, visible);
}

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

// trackAudio counts the AudioContexts made and the AudioBufferSourceNodes
// started, stopped, disconnected, and ended; the real Web Audio APIs still
// run. With silent, notes are decoded but never really started, so they
// never end by themselves.
function trackAudio(page, { silent = false } = {}) {
  return page.addInitScript((silent) => {
    const a = (window.gmAudio = { contexts: 0, started: 0, stopped: 0, disconnected: 0, ended: 0, duration: 0 });
    const Real = window.AudioContext;
    window.AudioContext = class extends Real {
      constructor(...args) {
        super(...args);
        a.contexts++;
        window.gmContext = this;
      }
    };
    const node = AudioBufferSourceNode.prototype;
    const { start, stop, disconnect } = node;
    node.start = function (...args) {
      a.started++;
      a.duration = this.buffer.duration;
      this.addEventListener("ended", () => a.ended++);
      if (!silent) start.apply(this, args);
    };
    node.stop = function (...args) {
      a.stopped++;
      if (!silent) stop.apply(this, args);
    };
    node.disconnect = function (...args) {
      a.disconnected++;
      return disconnect.apply(this, args);
    };
  }, silent);
}

const audio = (page) =>
  page.evaluate(() => ({ ...window.gmAudio, state: window.gmContext ? window.gmContext.state : "none" }));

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
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    // The next poll shows the mark the save made, next to the draft.
    await expect(badges(page)).toHaveText(["1"]);
    expect(await overlayState(page)).toBe("draft");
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
const confirmRow = (page) => page.locator(".gmark-notice .gmark-confirm");
const notice = (page) => page.locator(".gmark-notice");
const plays = (page) => page.locator(".gmark-play");
const loadingLabel = (page) => page.locator(".gmark-list .gmark-loading");
const empty = (page) => page.locator(".gmark-panel .gmark-empty");
const EMPTY = "No voice notes or previews";
const MONO = "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace";

// voiceText matches a voice note row's text with the recording's size, which
// varies from run to run, as in "Voice note 1 (12 KB)".
const voiceText = (k) => new RegExp(`^Voice note ${k} \\(\\d+ (B|KB)\\)$`);
const voiceRow = (k) => expect.stringMatching(voiceText(k));

// menuRows returns the text of each row in the menu's list.
function menuRows(page) {
  return panel(page)
    .locator(".gmark-list li")
    .evaluateAll((lis) => lis.map((li) => li.textContent));
}

// setFileTime sets a file's modification time to the RFC 3339 time at.
function setFileTime(file, at) {
  const t = new Date(at);
  fs.utimesSync(file, t, t);
}

// savedMark saves a mark on #target and clears what the page has seen.
async function savedMark(page, gm, tap = false, file = "index.html") {
  await open(page, gm, file);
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

// binLook returns whether the bin shows its icon, its text, and its size.
function binLook(page) {
  return bin(page).evaluate((el) => {
    const r = el.getBoundingClientRect();
    return { icon: !!el.querySelector("svg"), text: el.textContent, width: r.width, height: r.height };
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

// holdReloadAfterSave lets GET /marks through until a mark is posted, then
// reads the server's answer to the next one (the reload after the save, or
// a poll sent while saving) at once but holds it back until release is
// called. held resolves once it is held.
function holdReloadAfterSave(page, gm) {
  let release;
  let onHeld;
  const released = new Promise((resolve) => (release = resolve));
  const held = new Promise((resolve) => (onHeld = resolve));
  let posted = false;
  let holding = false;
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url() === `${gm.base}/marks`) posted = true;
  });
  const route = page.route(
    (url) => url.href.startsWith(`${gm.base}/marks?`),
    async (r) => {
      if (r.request().method() !== "GET" || !posted || holding) return r.continue();
      holding = true;
      const response = await r.fetch();
      onHeld();
      await released;
      await r.fulfill({ response }).catch(() => {});
    }
  );
  return route.then(() => ({ held, release }));
}

// trackLists counts the GET /marks requests the page sends, and the most
// that were in flight at once.
function trackLists(page, gm) {
  const lists = { sent: 0, inFlight: 0, maxInFlight: 0 };
  const isList = (r) => r.method() === "GET" && r.url().startsWith(`${gm.base}/marks?`);
  page.on("request", (r) => {
    if (!isList(r)) return;
    lists.sent++;
    lists.inFlight++;
    lists.maxInFlight = Math.max(lists.maxInFlight, lists.inFlight);
  });
  const done = (r) => isList(r) && lists.inFlight--;
  page.on("requestfinished", done);
  page.on("requestfailed", done);
  return lists;
}

// holdNextList reads the server's answer to the next GET /marks at once but
// holds it back until release is called. held resolves once it is held.
function holdNextList(page, gm) {
  let release;
  let onHeld;
  const released = new Promise((resolve) => (release = resolve));
  const held = new Promise((resolve) => (onHeld = resolve));
  let holding = false;
  const route = page.route(
    (url) => url.href.startsWith(`${gm.base}/marks?`),
    async (r) => {
      if (r.request().method() !== "GET" || holding) return r.continue();
      holding = true;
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
    await expect(empty(page)).toHaveCount(0);
  });

  test("a reload sent before a voice note upload does not hide the new note", async ({ page, gm }) => {
    await trackMedia(page);
    const hold = await holdReloadAfterSave(page, gm);
    await savedMark(page, gm);
    await hold.held;
    await openMenu(page);
    await recordInMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveText([voiceText(1)]);
    await Promise.all([page.waitForResponse(isMarksList(gm)), hold.release()]);
    await page.waitForTimeout(200);
    await expect(panel(page).locator(".gmark-list li")).toHaveText([voiceText(1)]);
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
    // One short line for a mark with neither voice notes nor previews.
    await expect(empty(page)).toHaveText([EMPTY]);
    await expect(panel(page).locator(".gmark-list")).toHaveCount(0);
    await expect(button(page)).toBeHidden();

    // A tap in the panel keeps it open and does not reach the page.
    await panel(page).locator(".gmark-title").click();
    expect(await overlayState(page)).toBe("menu");
    expect(await page.evaluate(() => window.targetClicks)).toBe(0);

    // A tap outside the panel closes the menu, and the page still gets it.
    await page.mouse.click(...Object.values(await center(page, "#target")));
    expect(await page.evaluate(() => window.targetClicks)).toBe(1);
    await waitIdle(page);
    await expect(panel(page)).toBeHidden();
    await expect(button(page)).toBeVisible();

    await openMenu(page);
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

  test("the header holds the heading, then record, bin, and close in matching rings, and there is no bottom row", async ({ page, gm }) => {
    await savedMark(page, gm);
    await openMenu(page);
    const head = panel(page).locator(".gmark-head");
    await expect(head.locator(".gmark-title")).toHaveText("M-1");
    await expect(closeButton(page)).toHaveAccessibleName("gmark: close menu");
    await expect(menuRecord(page)).toHaveAccessibleName("gmark: record a voice note");
    await expect(bin(page)).toHaveAccessibleName("gmark: delete M-1");
    const tools = await head.locator(".gmark-tools > *").evaluateAll((els) => els.map((e) => e.className));
    expect(tools).toEqual(["gmark-tool gmark-mrecord", "gmark-tool gmark-bin", "gmark-tool gmark-close"]);
    await expect(panel(page).locator(".gmark-actions")).toHaveCount(0);
    await expect(page.locator(".gmark-outlines")).toHaveCount(0);

    // Three 32-pixel rings, evenly spaced, with close in the panel's
    // top-right corner, all level with the heading on the left.
    const p = await panel(page).boundingBox();
    const t = await head.locator(".gmark-title").boundingBox();
    const boxes = [];
    for (const b of [menuRecord(page), bin(page), closeButton(page)]) boxes.push(await b.boundingBox());
    const [r, b, c] = boxes;
    for (const x of boxes) {
      expect(x).toMatchObject({ width: 32, height: 32 });
      expect(Math.abs(x.y + x.height / 2 - (t.y + t.height / 2))).toBeLessThanOrEqual(2);
    }
    expect(r.x).toBeGreaterThan(t.x + t.width);
    expect(b.x - (r.x + r.width)).toBe(8);
    expect(c.x - (b.x + b.width)).toBe(8);
    expect(p.x + p.width - (c.x + c.width)).toBeLessThanOrEqual(24);
    expect(c.y - p.y).toBeLessThanOrEqual(24);
    const rings = await page.evaluate(() => {
      const root = document.querySelector("gmark-overlay").shadowRoot;
      return [".gmark-mrecord", ".gmark-bin", ".gmark-close"].map((sel) => {
        const el = root.querySelector(sel);
        const s = getComputedStyle(el);
        const svg = el.querySelector("svg").getBoundingClientRect();
        const box = el.getBoundingClientRect();
        return {
          radius: s.borderTopLeftRadius,
          border: s.borderTopWidth + " " + s.borderTopStyle + " " + s.borderTopColor,
          background: s.backgroundColor,
          dx: Math.abs(svg.x + svg.width / 2 - (box.x + box.width / 2)) <= 0.5,
          dy: Math.abs(svg.y + svg.height / 2 - (box.y + box.height / 2)) <= 0.5,
          // The tap at the ring's edge, just outside it, still reaches it.
          edge: root.elementFromPoint(box.x - 3, box.y + box.height / 2) === el
        };
      });
    });
    expect(rings).toEqual(
      Array(3).fill({ radius: "50%", border: "1px solid rgb(208, 215, 222)", background: WHITE, dx: true, dy: true, edge: true })
    );

    // A light card: white surface, dark monospace heading, muted sans-serif
    // body text, generous padding, and a fine edge with a soft shadow.
    const look = await page.evaluate(() => {
      const root = document.querySelector("gmark-overlay").shadowRoot;
      const panel = getComputedStyle(root.querySelector(".gmark-panel"));
      const title = getComputedStyle(root.querySelector(".gmark-title"));
      const empty = getComputedStyle(root.querySelector(".gmark-empty"));
      return {
        title: title.fontFamily,
        titleColor: title.color,
        empty: empty.fontFamily,
        emptyColor: empty.color,
        background: panel.backgroundColor,
        padding: Math.min(parseFloat(panel.paddingLeft), parseFloat(panel.paddingTop)),
        radius: parseFloat(panel.borderTopLeftRadius),
        border: panel.borderTopWidth,
        shadow: panel.boxShadow !== "none"
      };
    });
    expect(look.title).toBe(MONO);
    expect(look.empty).not.toContain("monospace");
    expect(look.padding).toBeGreaterThanOrEqual(20);
    expect(look.radius).toBeGreaterThanOrEqual(14);
    expect(look).toMatchObject({
      background: WHITE,
      titleColor: "rgb(31, 35, 40)",
      emptyColor: "rgb(87, 96, 106)",
      border: "1px",
      shadow: true
    });

    // While deleting, close is greyed out and ignores taps.
    let release;
    const held = new Promise((r) => (release = r));
    await page.route(`${gm.base}/marks/M-1`, async (route) => {
      if (route.request().method() !== "DELETE") return route.continue();
      await held;
      return route.continue();
    });
    await bin(page).click();
    await bin(page).click();
    await expect.poll(() => overlayState(page)).toBe("deleting");
    expect(await closeButton(page).evaluate((e) => getComputedStyle(e).opacity)).toBe("0.5");
    await closeButton(page).click();
    expect(await overlayState(page)).toBe("deleting");
    release();
    await waitIdle(page);
    await expect(badges(page)).toHaveCount(0);
  });

  test("voice notes and previews are listed together, oldest first", async ({ page, gm }) => {
    await trackMedia(page);
    await trackAudio(page, { silent: true });
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);
    await expect.poll(() => menuRows(page)).toEqual([voiceRow(1)]);
    await recordInMenu(page);
    await expect.poll(() => menuRows(page)).toEqual([voiceRow(1), voiceRow(2)]);

    // Voice note 2 and preview 2 share a second: the voice note comes first.
    const folder = path.join(gm.dataDir, "marks", "M-1");
    setFileTime(path.join(folder, "voice-1.webm"), "2026-12-24T10:00:00Z");
    setFileTime(path.join(folder, "voice-2.webm"), "2026-12-24T10:02:00.700Z");
    const preview = (k, at, summary) =>
      fs.writeFileSync(
        path.join(folder, `preview-${k}.json`),
        JSON.stringify({ schema_version: 1, number: k, order: k, created_at: at, summary, css: "", script: "" })
      );
    preview(3, "2026-12-24T10:03:00Z", "Undo the border");
    preview(1, "2026-12-24T10:01:00Z", "Make it green");
    preview(2, "2026-12-24T10:02:00Z", "Add a border");
    const ordered = [voiceRow(1), "1. Make it green", voiceRow(2), "2. Add a border", "3. Undo the border"];
    await expect.poll(() => menuRows(page), { timeout: 5000 }).toEqual(ordered);
    // The play buttons hold SVG icons, so a row's text is only its label and size.
    await expect(panel(page).locator(".gmark-list li")).toHaveText([
      voiceText(1),
      "1. Make it green",
      voiceText(2),
      "2. Add a border",
      "3. Undo the border"
    ]);
    await expect(empty(page)).toHaveCount(0);

    // Labels and preview numbers are monospace; summaries are not.
    const fonts = await page.evaluate(() => {
      const root = document.querySelector("gmark-overlay").shadowRoot;
      const font = (sel) => getComputedStyle(root.querySelector(sel)).fontFamily;
      return [font(".gmark-label"), font(".gmark-num"), font(".gmark-summary")];
    });
    expect(fonts.slice(0, 2)).toEqual([MONO, MONO]);
    expect(fonts[2]).not.toContain("monospace");

    // Play works on each note in the mixed list.
    await expect(plays(page)).toHaveCount(2);
    for (const [i, k] of [[0, 1], [1, 2]]) {
      const [res] = await Promise.all([
        page.waitForResponse((r) => r.url() === `${gm.base}/marks/M-1/voice/${k}` && r.request().method() === "GET"),
        plays(page).nth(i).click()
      ]);
      expect(res.status()).toBe(200);
      await expect(plays(page).nth(i)).toHaveAttribute("data-state", "playing");
      await expect(plays(page).nth(i)).toHaveAttribute("aria-label", `gmark: stop voice note ${k}`);
      await expect.poll(() => audio(page)).toMatchObject({ started: i + 1 });
    }
    await expect(plays(page).nth(0)).toHaveAttribute("data-state", "idle");
    await expect(message(page)).not.toHaveText("voice note cannot be played");
  });

  test("items without a usable created_at fall back to voice notes first, then previews, by number", async ({ page, gm }) => {
    const errors = [];
    page.on("pageerror", (e) => errors.push(String(e)));
    await savedMark(page, gm);
    const folder = path.join(gm.dataDir, "marks", "M-1");
    fs.mkdirSync(folder, { recursive: true });
    fs.writeFileSync(path.join(folder, "voice-1.webm"), "x");
    fs.writeFileSync(path.join(folder, "voice-2.webm"), "y");
    setFileTime(path.join(folder, "voice-1.webm"), "2026-12-24T10:05:00Z");
    setFileTime(path.join(folder, "voice-2.webm"), "2026-12-24T10:06:00Z");
    writePreview(gm, "M-1", 1, 1, "Earlier");
    // As an older server would answer: one voice note has no created_at.
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/marks?`),
      async (route) => {
        if (route.request().method() !== "GET") return route.continue();
        const response = await route.fetch();
        const list = await response.json();
        for (const m of list) if (m.voice_notes[1]) delete m.voice_notes[1].created_at;
        return route.fulfill({ response, json: list });
      }
    );
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await openMenu(page);
    await expect.poll(() => menuRows(page)).toEqual(["Voice note 1 (1 B)", "Voice note 2 (1 B)", "1. Earlier"]);
    expect(errors).toEqual([]);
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
    // While recording, the overlay does not catch Escape (0002 §6.1), so the
    // page sees it; the check at the end is about taps.
    await page.evaluate(() => (window.pageEvents = []));
    await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBe(1);
    await page.waitForTimeout(300);
    await menuRecord(page).click();

    await expect(panel(page).locator(".gmark-list li")).toHaveText([voiceText(1)]);
    await expect.poll(() => overlayState(page)).toBe("menu");
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);
    expect(uploads).toHaveLength(1);
    expect(uploads[0].headers()["content-type"]).toBe("audio/webm");
    expect(await uploads[0].headerValue("x-gmark-token")).toBe(gm.token);
    expect(await trackStates(page)).toEqual(["ended"]);

    await recordInMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveText([voiceText(1), voiceText(2)]);
    expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm", "voice-2.webm"]);
    expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
  });

  test("play fetches the note with the token and plays it with Web Audio, outside the page", async ({ page, gm }) => {
    await trackMedia(page);
    await trackAudio(page, { silent: true });
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);
    await expect(plays(page)).toHaveCount(1);
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    await expect(plays(page)).toHaveAttribute("aria-label", "gmark: play voice note 1");

    const [res] = await Promise.all([
      page.waitForResponse((r) => r.url() === `${gm.base}/marks/M-1/voice/1` && r.request().method() === "GET"),
      plays(page).click()
    ]);
    expect(res.status()).toBe(200);
    expect(res.headers()["content-type"]).toBe("audio/webm");
    expect(await res.request().headerValue("x-gmark-token")).toBe(gm.token);
    await expect.poll(() => audio(page)).toMatchObject({ started: 1, stopped: 0 });
    expect((await audio(page)).duration).toBeGreaterThan(0);
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await expect(plays(page)).toHaveAttribute("aria-label", "gmark: stop voice note 1");
    expect(await page.evaluate(() => document.querySelectorAll("audio, video").length)).toBe(0);

    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    expect(await audio(page)).toMatchObject({ started: 1, stopped: 1, disconnected: 1 });

    // Closing the menu stops a note that is playing; the page keeps one AudioContext.
    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await expect.poll(() => audio(page)).toMatchObject({ started: 2 });
    await page.keyboard.press("Escape");
    await waitIdle(page);
    expect(await audio(page)).toMatchObject({ contexts: 1, started: 2, stopped: 2, disconnected: 2 });
  });

  test("on a page with Gitomat's strict CSP, a voice note plays, stops, and ends with no CSP violation", async ({ page, gm }) => {
    await trackMedia(page);
    await trackAudio(page);
    await page.addInitScript(() => {
      window.gmViolations = [];
      document.addEventListener("securitypolicyviolation", (e) => {
        window.gmViolations.push(`${e.effectiveDirective} ${e.blockedURI}`);
      });
    });
    await savedMark(page, gm, false, "strict.html");
    await openMenu(page);
    await recordInMenu(page, 1500);
    await expect(plays(page)).toHaveCount(1);

    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await expect.poll(() => audio(page)).toMatchObject({ started: 1, state: "running" });
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    expect(await audio(page)).toMatchObject({ stopped: 1, disconnected: 1 });

    // A note that ends by itself puts the button back to play.
    await plays(page).click();
    await expect.poll(() => audio(page)).toMatchObject({ started: 2 });
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await expect.poll(() => audio(page), { timeout: 5000 }).toMatchObject({ ended: 2 });
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    await expect(plays(page)).toHaveAttribute("aria-label", "gmark: play voice note 1");
    await expect(message(page)).not.toHaveText("voice note cannot be played");

    // The menu keeps its own look under the strict policy, and the header's
    // close button closes it.
    await expect.poll(() => menuRows(page)).toEqual([voiceRow(1)]);
    const look = await page.evaluate(() => {
      const root = document.querySelector("gmark-overlay").shadowRoot;
      return {
        title: getComputedStyle(root.querySelector(".gmark-title")).fontFamily,
        border: getComputedStyle(root.querySelector(".gmark-panel")).borderTopWidth,
        background: getComputedStyle(root.querySelector(".gmark-panel")).backgroundColor,
        close: root.querySelector(".gmark-head .gmark-close").getBoundingClientRect().width,
        icon: root.querySelector(".gmark-play svg polygon").getBoundingClientRect().width > 0
      };
    });
    expect(look).toEqual({ title: MONO, border: "1px", background: WHITE, close: 32, icon: true });
    await closeButton(page).click();
    await waitIdle(page);
    await expect(panel(page)).toBeHidden();
    expect(await page.evaluate(() => window.gmViolations)).toEqual([]);
  });

  test("a voice note whose download takes over 5 seconds still plays", async ({ page, gm }) => {
    test.setTimeout(60000);
    await trackMedia(page);
    await trackAudio(page);
    const errors = [];
    page.on("console", (m) => /NotAllowedError/.test(m.text()) && errors.push(m.text()));
    page.on("pageerror", (e) => errors.push(String(e)));
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page, 1500);
    let release;
    const held = new Promise((r) => (release = r));
    await page.route(`${gm.base}/marks/M-1/voice/1`, async (route) => {
      if (route.request().method() !== "GET") return route.continue();
      await held;
      return route.continue();
    });

    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "loading");
    await expect(plays(page)).toHaveAttribute("aria-label", "gmark: stop voice note 1");
    await expect(loadingLabel(page)).toHaveText("loading\u2026");
    // The AudioContext is made and running inside the tap, before the download ends.
    await expect.poll(() => audio(page)).toMatchObject({ contexts: 1, state: "running", started: 0 });
    await page.waitForTimeout(5500);
    await expect(loadingLabel(page)).toHaveText("loading\u2026");
    release();

    await expect.poll(() => audio(page)).toMatchObject({ started: 1 });
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await expect(loadingLabel(page)).toHaveText("");
    await expect(message(page)).not.toHaveText("voice note cannot be played");
    expect(errors).toEqual([]);
  });

  test("hiding the page, as when switching tabs, stops a note that is playing or loading", async ({ page, gm }) => {
    await trackMedia(page);
    await trackAudio(page, { silent: true });
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);

    await plays(page).click();
    await expect.poll(() => audio(page)).toMatchObject({ started: 1 });
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await setVisible(page, false);
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    expect(await audio(page)).toMatchObject({ started: 1, stopped: 1, disconnected: 1 });
    await setVisible(page, true);

    // A download that finishes after the page was hidden does not start playing.
    let release;
    const held = new Promise((r) => (release = r));
    let fetched;
    const sent = new Promise((r) => (fetched = r));
    await page.route(`${gm.base}/marks/M-1/voice/1`, async (route) => {
      if (route.request().method() !== "GET") return route.continue();
      fetched();
      await held;
      return route.continue();
    });
    await plays(page).click();
    await sent;
    await expect(plays(page)).toHaveAttribute("data-state", "loading");
    await setVisible(page, false);
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    await expect(loadingLabel(page)).toHaveText("");
    const reply = page.waitForResponse(`${gm.base}/marks/M-1/voice/1`);
    release();
    await reply;
    await page.waitForTimeout(300);
    expect(await audio(page)).toMatchObject({ started: 1 });
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    expect(await overlayState(page)).toBe("menu");
  });

  test("play and stop are bold SVG icons centred in their circle", async ({ page, gm }) => {
    await trackMedia(page);
    await trackAudio(page, { silent: true });
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);
    await expect(plays(page)).toHaveCount(1);

    // shape returns the icon's shape and size, and how far its centre lies
    // from the button's centre.
    const shape = () =>
      plays(page).evaluate((el) => {
        const svg = el.querySelector("svg");
        const shapes = svg.querySelectorAll("polygon, rect");
        const b = el.getBoundingClientRect();
        const s = svg.getBoundingClientRect();
        const r = shapes[0].getBoundingClientRect();
        return {
          shapes: Array.from(shapes, (n) => n.nodeName),
          text: el.textContent,
          hidden: svg.getAttribute("aria-hidden"),
          fill: getComputedStyle(shapes[0]).fill,
          svg: [s.width, s.height],
          dx: r.x + r.width / 2 - (b.x + b.width / 2),
          dy: r.y + r.height / 2 - (b.y + b.height / 2),
          size: Math.max(r.width, r.height)
        };
      });

    const play = await shape();
    expect(play).toMatchObject({ shapes: ["polygon"], text: "", hidden: "true", fill: "rgb(31, 35, 40)", svg: [16, 16] });
    // The triangle's box sits slightly right of centre, so its centroid is centred.
    expect(play.dx).toBeGreaterThanOrEqual(0);
    expect(play.dx).toBeLessThanOrEqual(2.5);
    expect(Math.abs(play.dy)).toBeLessThanOrEqual(0.5);
    expect(play.size).toBeGreaterThanOrEqual(10);
    await expect(plays(page)).toHaveAccessibleName("gmark: play voice note 1");

    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    const stop = await shape();
    expect(stop).toMatchObject({ shapes: ["rect"], text: "", hidden: "true", svg: [16, 16] });
    expect(Math.abs(stop.dx)).toBeLessThanOrEqual(0.5);
    expect(Math.abs(stop.dy)).toBeLessThanOrEqual(0.5);
    expect(stop.size).toBeGreaterThanOrEqual(8);
    await expect(plays(page)).toHaveAccessibleName("gmark: stop voice note 1");
  });

  test("each voice note shows its size in brackets when the size is known", async ({ page, gm }) => {
    await savedMark(page, gm);
    const folder = path.join(gm.dataDir, "marks", "M-1");
    fs.mkdirSync(folder, { recursive: true });
    for (let k = 1; k <= 6; k++) {
      fs.writeFileSync(path.join(folder, `voice-${k}.webm`), "x");
      setFileTime(path.join(folder, `voice-${k}.webm`), `2026-12-24T10:0${k}:00Z`);
    }
    // Sizes as the server could report them, including missing and unusable ones.
    const sizes = [500, 48 * 1024, 1.2 * 1024 * 1024, 0, "12", undefined];
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/marks?`),
      async (route) => {
        if (route.request().method() !== "GET") return route.continue();
        const response = await route.fetch();
        const list = await response.json();
        for (const m of list) m.voice_notes.forEach((v, i) => (v.bytes = sizes[i]));
        return route.fulfill({ response, json: list });
      }
    );
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await openMenu(page);
    await expect.poll(() => menuRows(page)).toEqual([
      "Voice note 1 (500 B)",
      "Voice note 2 (48 KB)",
      "Voice note 3 (1.2 MB)",
      "Voice note 4",
      "Voice note 5",
      "Voice note 6"
    ]);
    await expect(panel(page).locator(".gmark-size")).toHaveCount(3);
    const look = await panel(page)
      .locator(".gmark-size")
      .first()
      .evaluate((e) => ({ color: getComputedStyle(e).color, font: getComputedStyle(e).fontFamily }));
    expect(look).toEqual({ color: "rgb(87, 96, 106)", font: MONO });
    // Nothing is loading, so no row says so.
    await expect(panel(page).getByText("loading\u2026")).toHaveCount(0);
  });

  test("'loading…' shows only while a note is fetched and decoded, and clears on cancel and on error", async ({ page, gm }) => {
    await trackMedia(page);
    await trackAudio(page, { silent: true });
    await savedMark(page, gm);
    await openMenu(page);
    await recordInMenu(page);
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    await expect(panel(page).getByText("loading\u2026")).toHaveCount(0);

    // holdNote holds the next reply for the note until release is called,
    // then answers it with the server's reply, or with a 500 when fail is set.
    const holdNote = async (fail) => {
      let release;
      const released = new Promise((r) => (release = r));
      let onSent;
      const sent = new Promise((r) => (onSent = r));
      await page.unroute(`${gm.base}/marks/M-1/voice/1`);
      await page.route(`${gm.base}/marks/M-1/voice/1`, async (route) => {
        if (route.request().method() !== "GET") return route.continue();
        onSent();
        await released;
        if (!fail) return route.continue();
        return route.fulfill({
          status: 500,
          contentType: "application/json",
          headers: { "Access-Control-Allow-Origin": gm.origin },
          body: '{"error":"disk"}'
        });
      });
      return { sent, release };
    };
    const row = panel(page).locator(".gmark-list li").first();

    // Loading, then playing as soon as the note starts.
    let hold = await holdNote(false);
    await plays(page).click();
    await hold.sent;
    await expect(plays(page)).toHaveAttribute("data-state", "loading");
    await expect(plays(page)).toHaveAccessibleName("gmark: stop voice note 1");
    await expect(row.locator(".gmark-loading")).toHaveText("loading\u2026");
    await expect(row.locator(".gmark-loading")).toBeVisible();
    await expect(row).toHaveText(/^Voice note 1 \(\d+ (B|KB)\) loading\u2026$/);
    expect(await audio(page)).toMatchObject({ started: 0 });
    hold.release();
    await expect.poll(() => audio(page)).toMatchObject({ started: 1 });
    await expect(plays(page)).toHaveAttribute("data-state", "playing");
    await expect(row.locator(".gmark-loading")).toHaveText("");
    await expect(row.locator(".gmark-loading")).toBeHidden();
    await expect(row).toHaveText(voiceText(1));
    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "idle");

    // Tapping while loading cancels; the late reply is not played.
    hold = await holdNote(false);
    await plays(page).click();
    await hold.sent;
    await expect(row.locator(".gmark-loading")).toHaveText("loading\u2026");
    await plays(page).click();
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    await expect(plays(page)).toHaveAccessibleName("gmark: play voice note 1");
    await expect(row.locator(".gmark-loading")).toHaveText("");
    const late = page.waitForResponse(`${gm.base}/marks/M-1/voice/1`);
    hold.release();
    await late;
    await page.waitForTimeout(300);
    expect(await audio(page)).toMatchObject({ started: 1 });
    await expect(plays(page)).toHaveAttribute("data-state", "idle");

    // An error reply clears it and says the note cannot be played.
    hold = await holdNote(true);
    await plays(page).click();
    await hold.sent;
    await expect(row.locator(".gmark-loading")).toHaveText("loading\u2026");
    hold.release();
    await expect(message(page)).toHaveText("voice note cannot be played");
    await expect(plays(page)).toHaveAttribute("data-state", "idle");
    await expect(row.locator(".gmark-loading")).toHaveText("");
    expect(await audio(page)).toMatchObject({ started: 1 });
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
    await expect(empty(page)).toHaveText(EMPTY);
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
    await expect(panel(page).locator(".gmark-list li")).toHaveText([voiceText(1)]);

    await expect(bin(page)).toHaveAccessibleName("gmark: delete M-1");
    expect(await binLook(page)).toMatchObject({ icon: true, text: "", width: 32, height: 32 });
    await expect(confirmRow(page)).toHaveCount(0);
    await bin(page).click();
    // The bin turns red and keeps its size; the question shows right below
    // the header, above the list.
    await expect(confirmRow(page)).toHaveText("Delete M-1?");
    await expect(bin(page)).toHaveAccessibleName("gmark: delete M-1");
    expect(await bin(page).evaluate((e) => getComputedStyle(e).backgroundColor)).toBe(RED);
    expect(await binLook(page)).toMatchObject({ icon: true, text: "", width: 32, height: 32 });
    const head = await panel(page).locator(".gmark-head").boundingBox();
    const ask = await confirmRow(page).boundingBox();
    const list = await panel(page).locator(".gmark-list").boundingBox();
    expect(ask.y).toBeGreaterThanOrEqual(head.y + head.height);
    expect(list.y).toBeGreaterThanOrEqual(ask.y + ask.height);
    expect(await confirmRow(page).evaluate((e) => getComputedStyle(e).backgroundColor)).toBe(RED);
    // Any other tap takes the first one back.
    await panel(page).locator(".gmark-title").click();
    await expect(confirmRow(page)).toHaveCount(0);
    expect(await bin(page).evaluate((e) => getComputedStyle(e).backgroundColor)).toBe(WHITE);
    // A tap on the page closes the menu, which takes it back too.
    await bin(page).click();
    await page.mouse.click(...Object.values(await center(page, "#target")));
    await waitIdle(page);
    expect(gm.marks()).toHaveLength(1);
    await openMenu(page);
    await expect(confirmRow(page)).toHaveCount(0);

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

  test("sticky header: only the list scrolls, and the header and delete question stay in view, under a strict CSP", async ({ page, gm }) => {
    await page.addInitScript(() => {
      window.gmViolations = [];
      document.addEventListener("securitypolicyviolation", (e) => {
        window.gmViolations.push(`${e.effectiveDirective} ${e.blockedURI}`);
      });
    });
    await savedMark(page, gm, false, "strict.html");
    const layout = () =>
      page.evaluate(() => {
        const root = document.querySelector("gmark-overlay").shadowRoot;
        const p = root.querySelector(".gmark-panel");
        const body = root.querySelector(".gmark-body");
        const box = (el) => {
          const r = el.getBoundingClientRect();
          return { x: r.x, y: r.y, width: r.width, height: r.height, bottom: r.bottom };
        };
        // shown says whether a header control is the topmost element at its
        // centre, so it is neither scrolled away nor covered.
        const shown = (el) => {
          const r = el.getBoundingClientRect();
          return root.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2) === el.closest("button, h2");
        };
        const head = [".gmark-title", ".gmark-mrecord", ".gmark-bin", ".gmark-close"].map((s) => root.querySelector(s));
        return {
          panel: box(p),
          panelStyle: [getComputedStyle(p).display, getComputedStyle(p).flexDirection, getComputedStyle(p).overflow],
          panelScroll: p.scrollTop,
          head: box(root.querySelector(".gmark-head")),
          heads: head.map(box),
          headShown: head.map(shown),
          body: box(body),
          bodyStyle: getComputedStyle(body).overflowY,
          scroll: { top: body.scrollTop, height: body.scrollHeight, client: body.clientHeight },
          actions: root.querySelectorAll(".gmark-actions").length
        };
      });

    // With nothing to list, the card is compact and nothing scrolls.
    await openMenu(page);
    await expect(empty(page)).toHaveText(EMPTY);
    let l = await layout();
    expect(l.panelStyle).toEqual(["flex", "column", "hidden"]);
    expect(l.bodyStyle).toBe("auto");
    expect(l.actions).toBe(0);
    expect(l.scroll.height).toBeLessThanOrEqual(l.scroll.client);
    expect(l.panel.height).toBeLessThan(160);
    await closeButton(page).click();
    await waitIdle(page);

    for (let k = 1; k <= 14; k++) propose(gm, "M-1", `Preview number ${k} with a longer summary`, { css: `#p${k} { color: red; }` });
    await openMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveCount(14);
    l = await layout();
    const before = l;
    expect(l.scroll.height).toBeGreaterThan(l.scroll.client);
    expect(l.body.y).toBeGreaterThanOrEqual(l.head.bottom);
    expect(l.panel.height).toBeLessThanOrEqual(page.viewportSize().height / 2 - 16 + 1);

    // Scrolling the list to the end leaves the card and its header where
    // they were, and the last row comes into view.
    await panel(page).locator(".gmark-body").evaluate((b) => (b.scrollTop = b.scrollHeight));
    l = await layout();
    expect(l.scroll.top).toBeGreaterThan(0);
    expect(l.panelScroll).toBe(0);
    expect(l.panel).toEqual(before.panel);
    expect(l.heads).toEqual(before.heads);
    expect(l.headShown).toEqual([true, true, true, true]);
    await expect(panel(page).locator(".gmark-list li").last()).toBeInViewport();
    await expect(panel(page).locator(".gmark-list li").first()).not.toBeInViewport();
    // The wheel scrolls the list, not the card.
    const fresh = await layout();
    await panel(page).locator(".gmark-body").evaluate((b) => (b.scrollTop = 0));
    await page.mouse.move(fresh.body.x + 40, fresh.body.y + 40);
    await page.mouse.wheel(0, 200);
    await expect.poll(async () => (await layout()).scroll.top).toBeGreaterThan(0);
    expect((await layout()).heads).toEqual(before.heads);

    // The delete question shows right below the header, without scrolling
    // the list back, and a tap on it deletes the mark.
    await panel(page).locator(".gmark-body").evaluate((b) => (b.scrollTop = b.scrollHeight));
    await bin(page).click();
    await expect(confirmRow(page)).toHaveText("Delete M-1?");
    await expect(confirmRow(page)).toBeInViewport();
    l = await layout();
    const ask = await confirmRow(page).boundingBox();
    expect(ask.y).toBeGreaterThanOrEqual(l.head.bottom);
    expect(l.body.y).toBeGreaterThanOrEqual(ask.y + ask.height);
    expect(l.scroll.top).toBeGreaterThan(0);
    expect(l.headShown).toEqual([true, true, true, true]);
    await confirmRow(page).click();
    await waitIdle(page);
    await expect(badges(page)).toHaveCount(0);
    expect(gm.marks()).toEqual([]);
    expect(await page.evaluate(() => window.gmViolations)).toEqual([]);
  });

  test("sticky header: the recording notice and messages show right below the header", async ({ page, gm }) => {
    await trackMedia(page);
    await savedMark(page, gm);
    for (let k = 1; k <= 14; k++) propose(gm, "M-1", `Preview ${k}`, { css: `#p${k} { color: red; }` });
    await openMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveCount(14);
    await panel(page).locator(".gmark-body").evaluate((b) => (b.scrollTop = b.scrollHeight));
    await expect(notice(page)).toBeHidden();

    await page.route(`${gm.base}/marks/M-1/voice`, (route) =>
      route.fulfill({ status: 413, contentType: "application/json", body: '{"error":"too large"}' })
    );
    await menuRecord(page).click();
    await expect.poll(() => overlayState(page)).toBe("menu-recording");
    await expect(notice(page)).toHaveText("recording\u2026");
    await expect(notice(page)).toBeInViewport();
    await expect(menuRecord(page)).toHaveAccessibleName("gmark: stop recording");
    await expect(menuRecord(page).locator("rect")).toHaveCount(1);
    const head = await panel(page).locator(".gmark-head").boundingBox();
    const n = await notice(page).boundingBox();
    const body = await panel(page).locator(".gmark-body").boundingBox();
    expect(n.y).toBeGreaterThanOrEqual(head.y + head.height);
    expect(body.y).toBeGreaterThanOrEqual(n.y + n.height);

    await page.waitForTimeout(300);
    await menuRecord(page).click();
    await expect(message(page)).toHaveText("voice note not saved");
    await expect(notice(page)).toBeHidden();
    await expect(menuRecord(page).locator("circle")).toHaveCount(1);
    // The message sits over the top of the list, inside the card, just
    // below the header.
    const p = await panel(page).boundingBox();
    const m = await message(page).boundingBox();
    const b = await panel(page).locator(".gmark-body").boundingBox();
    expect(m.y).toBeGreaterThanOrEqual(b.y);
    expect(m.y).toBeLessThanOrEqual(b.y + 16);
    expect(m.x + m.width).toBeLessThanOrEqual(p.x + p.width);
  });

  test.describe("unconfirmed results", () => {
    test("a voice note upload that took effect shows the new note", async ({ page, gm }) => {
      await trackMedia(page);
      await fail500(page, gm, "/marks/M-1/voice", "POST", true);
      await savedMark(page, gm);
      await openMenu(page);
      await Promise.all([page.waitForResponse(isMarksList(gm)), recordInMenu(page)]);
      await expect(message(page)).toHaveText(VOICE_NOT_CONFIRMED);
      await expect(panel(page).locator(".gmark-list li")).toHaveText([voiceText(1)]);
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
      await expect(empty(page)).toHaveText(EMPTY);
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
      await expect(confirmRow(page)).toHaveCount(0);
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
      await expect(panel(page).locator(".gmark-list li")).toHaveText([voiceText(1)]);
      expect(gm.voiceFiles("M-1")).toEqual(["voice-1.webm"]);

      await bin(page).tap();
      await bin(page).tap();
      await waitIdle(page);
      await expect(badges(page)).toHaveCount(0);
      expect(gm.marks()).toEqual([]);
      expect(gm.entries()).toEqual([".highest"]);
      expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
    });

    test("the header buttons are matching 32-pixel rings with centred icons that ignore page styles", async ({ page, gm }) => {
      await savedMark(page, gm, true);
      await page.addStyleTag({
        content: "svg, path, circle { display: none !important; stroke: lime !important; fill: red !important; }" +
          " button { padding: 0 30px !important; background: lime !important; }"
      });
      await openMenu(page, true);
      const looks = await page.evaluate(() => {
        const root = document.querySelector("gmark-overlay").shadowRoot;
        return [".gmark-mrecord", ".gmark-bin", ".gmark-close"].map((sel) => {
          const el = root.querySelector(sel);
          const r = el.getBoundingClientRect();
          const s = getComputedStyle(el);
          const svg = el.querySelector("svg");
          return {
            width: r.width,
            height: r.height,
            radius: s.borderTopLeftRadius,
            border: s.borderTopWidth,
            background: s.backgroundColor,
            text: el.textContent,
            icon: getComputedStyle(svg).display
          };
        });
      });
      expect(looks).toEqual(
        Array(3).fill({ width: 32, height: 32, radius: "50%", border: "1px", background: WHITE, text: "", icon: "block" })
      );
      // Record is a red dot; close keeps its quiet grey x.
      expect(await menuRecord(page).evaluate((el) => getComputedStyle(el.querySelector("circle")).fill)).toBe(RED);
      expect(await closeButton(page).evaluate((el) => getComputedStyle(el.querySelector("svg")).stroke)).toBe("rgb(87, 96, 106)");
      await closeButton(page).tap();
      await waitIdle(page);
      await openMenu(page, true);

      const icon = await bin(page).evaluate((el) => {
        const svg = el.querySelector("svg");
        const s = getComputedStyle(svg);
        const r = svg.getBoundingClientRect();
        return { display: s.display, stroke: s.stroke, fill: s.fill, width: r.width, height: r.height, text: el.textContent };
      });
      expect(icon).toEqual({ display: "block", stroke: "rgb(31, 35, 40)", fill: "none", width: 18, height: 18, text: "" });

      await bin(page).tap();
      await expect(confirmRow(page)).toHaveText("Delete M-1?");
      await panel(page).locator(".gmark-title").tap();
      await expect(confirmRow(page)).toHaveCount(0);
      await expect(bin(page).locator("svg")).toHaveCount(1);
      expect(await binLook(page)).toMatchObject({ width: 32, height: 32 });
      expect(gm.marks()).toHaveLength(1);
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
      await trackAudio(page, { silent: true });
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
      await expect(plays(page)).toHaveAttribute("data-state", "playing");
      await expect.poll(() => audio(page)).toMatchObject({ started: 1, stopped: 0 });
      await bin(page).click();
      await bin(page).click();
      await waitIdle(page);
      expect(await audio(page)).toMatchObject({ started: 1, stopped: 1 });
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

  // The load, the save, and the reload after saving, plus any polls.
  const toMarks = () => requests.filter((r) => r.url().startsWith(`${gm.base}/marks`) && r.method() !== "OPTIONS");
  await expect.poll(() => toMarks().filter((r) => r.method() === "GET").length).toBeGreaterThanOrEqual(2);
  expect(toMarks().filter((r) => r.method() !== "GET").map((r) => r.method())).toEqual(["POST"]);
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
  // No poll can meet the 401 before the save does.
  await setVisible(page, false);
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

    // The load, the save, and the reload after saving, plus any polls.
    await expect.poll(() => requests.filter((r) => r.method() === "GET").length).toBeGreaterThanOrEqual(2);
    expect(requests.filter((r) => r.method() !== "GET").map((r) => r.method())).toEqual(["POST"]);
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

// --- agent previews and polling (0002 spec §6.3, §6.7, §6.8, §6.9) ---

const GREEN = "rgb(0, 128, 0)";
const PREVIEW_RED = "rgb(255, 0, 0)";

const targetBackground = (page) =>
  page.evaluate(() => getComputedStyle(document.getElementById("target")).backgroundColor);

// previewStyles returns the names of the preview style sheets on
// document.adoptedStyleSheets, in order.
const previewStyles = (page) =>
  page.evaluate(() => document.adoptedStyleSheets.filter((s) => s.gmarkPreview).map((s) => s.gmarkPreview));

// previewStyleElements returns the data-gmark-preview names of the preview
// <style> elements in the document, in document order. The overlay uses them
// only where constructed style sheets are not available.
const previewStyleElements = (page) =>
  page.evaluate(() =>
    Array.from(document.querySelectorAll("style[data-gmark-preview]")).map((s) => s.getAttribute("data-gmark-preview"))
  );

// propose stores a proposal through MCP, as an agent would.
function propose(gm, id, summary, { css = "", script = "" } = {}) {
  return JSON.parse(gm.mcp("propose_preview", { id, summary, css, script }));
}

const GUID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

// cspMark opens csp.html, checks that its Content-Security-Policy really
// blocks inline styles and eval, and saves M-1 on #target.
async function cspMark(page, gm) {
  await open(page, gm, "csp.html");
  const blocked = await page.evaluate(() => {
    const s = document.createElement("style");
    s.textContent = "#target { background: rgb(0, 0, 255); }";
    document.head.appendChild(s);
    const inline = getComputedStyle(document.getElementById("target")).backgroundColor === "rgb(0, 0, 255)";
    s.remove();
    let evaluated = true;
    try {
      new Function("return 1")();
    } catch (e) {
      evaluated = false;
    }
    return { inline, evaluated };
  });
  expect(blocked).toEqual({ inline: false, evaluated: false });

  await arm(page);
  const c = await center(page, "#target");
  await page.mouse.click(c.x, c.y);
  await confirm(page);
  await waitForMarks(gm, 1);
  await waitIdle(page);
}

// twoMarks saves M-1 on #target and M-2 as a box over #area.
async function twoMarks(page, gm) {
  await savedMark(page, gm);
  await arm(page);
  await mouseDrag(page, { x: 45, y: 265 }, { x: 250, y: 330 });
  await confirm(page);
  await waitForMarks(gm, 2);
  await waitIdle(page);
  await expect(badges(page)).toHaveText(["1", "2"]);
}

test.describe("agent previews", () => {
  test("a preview proposed while the page is open appears within 3 seconds, without a reload", async ({ page, gm }) => {
    await savedMark(page, gm);
    await page.evaluate(() => (window.sameLoad = true));
    await openMenu(page);
    await expect(empty(page)).toHaveText(EMPTY);

    const p = propose(gm, "M-1", "Make the Choose Pro button green", { css: "#target { background: green; }" });
    expect(p).toMatchObject({ schema_version: 1, number: 1, order: 1 });
    await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);
    expect(await previewStyles(page)).toEqual(["M-1/1"]);
    const sheet = await page.evaluate(() => {
      const list = document.adoptedStyleSheets;
      const s = list[list.length - 1];
      return { name: s.gmarkPreview, css: Array.from(s.cssRules, (r) => r.cssText).join("\n") };
    });
    expect(sheet).toEqual({ name: "M-1/1", css: "#target { background: green; }" });
    expect(await previewStyleElements(page)).toEqual([]);
    expect(await page.evaluate(() => window.sameLoad)).toBe(true);

    // The open menu lists the new proposal.
    await expect(panel(page).locator(".gmark-list li")).toHaveText(["1. Make the Choose Pro button green"]);
    expect(await overlayState(page)).toBe("menu");
  });

  test("after a reload all previews are reapplied in order, each once", async ({ page, gm }) => {
    await twoMarks(page, gm);
    const run = (name) => `window.gmRuns = (window.gmRuns || []).concat(${JSON.stringify(name)});`;
    propose(gm, "M-2", "a", { css: "#target { background: green; }", script: run("M-2/1") });
    propose(gm, "M-1", "b", { script: run("M-1/1") });
    propose(gm, "M-2", "c", { css: "#target { color: red; }" });

    const check = async () => {
      await expect.poll(() => page.evaluate(() => window.gmRuns)).toEqual(["M-2/1", "M-1/1"]);
      await expect.poll(() => previewStyles(page)).toEqual(["M-2/1", "M-2/2"]);
      // Later polls apply nothing again.
      await page.waitForTimeout(2500);
      expect(await page.evaluate(() => window.gmRuns)).toEqual(["M-2/1", "M-1/1"]);
      expect(await previewStyles(page)).toEqual(["M-2/1", "M-2/2"]);
      expect(await targetBackground(page)).toBe(GREEN);
    };
    await check();
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await check();
  });

  for (const kind of ["css", "script"]) {
    test(`conflicting ${kind} proposals on different marks look the same live and after a reload`, async ({ page, gm }) => {
      await twoMarks(page, gm);
      const change = (colour) =>
        kind === "css"
          ? { css: `#target { background: ${colour}; }` }
          : { script: `document.getElementById("target").style.background = "${colour}";` };
      propose(gm, "M-2", "Make it green", change("green"));
      await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);
      propose(gm, "M-1", "Make it red", change("red"));
      await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(PREVIEW_RED);
      await page.waitForTimeout(2500);
      expect(await targetBackground(page)).toBe(PREVIEW_RED);

      // After a reload both come in one reply, and order wins over mark number.
      await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
      await expect.poll(() => targetBackground(page)).toBe(PREVIEW_RED);
      await page.waitForTimeout(500);
      expect(await targetBackground(page)).toBe(PREVIEW_RED);
    });
  }

  test("deleting the mark from its menu removes its CSS previews at once", async ({ page, gm }) => {
    await twoMarks(page, gm);
    const before = await targetBackground(page);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    propose(gm, "M-2", "red text", { css: "#target { color: red; }" });
    await expect.poll(() => previewStyles(page)).toEqual(["M-1/1", "M-2/1"]);
    await expect.poll(() => targetBackground(page)).toBe(GREEN);

    await openMenu(page, false, 0);
    await bin(page).click();
    await bin(page).click();
    await waitIdle(page);
    expect(await previewStyles(page)).toEqual(["M-2/1"]);
    expect(await targetBackground(page)).toBe(before);
    await expect(message(page)).toBeHidden();
    await expect(badges(page)).toHaveText(["2"]);
  });

  test("a script preview asks for a reload when its mark is deleted", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "Rename the button", { script: 'document.getElementById("target").textContent = "Go Pro";' });
    await expect(page.locator("#target")).toHaveText("Go Pro");

    gm.mcp("delete_mark", { id: "M-1" });
    await expect(message(page)).toHaveText("reload to remove the preview of M-1");
    await expect(badges(page)).toHaveCount(0);
    // gmark never reloads the page by itself.
    await expect(page.locator("#target")).toHaveText("Go Pro");
  });

  test("a failing script shows a message, and the overlay keeps working", async ({ page, gm }) => {
    const warnings = [];
    page.on("console", (m) => m.type() === "warning" && warnings.push(m.text()));
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    propose(gm, "M-1", "broken", { script: "throw new Error('boom')" });
    await expect(message(page)).toHaveText("preview M-1/2 failed");
    expect(warnings.some((w) => w.startsWith("gmark: preview M-1/2 failed"))).toBe(true);
    expect(await targetBackground(page)).toBe(GREEN);

    await arm(page);
    await mouseDrag(page, { x: 45, y: 265 }, { x: 250, y: 330 });
    await confirm(page);
    await waitForMarks(gm, 2);
    await waitIdle(page);
    await expect(badges(page)).toHaveText(["1", "2"]);
  });

  test("CSS and script previews show on a page whose CSP blocks inline styles and eval, and leave with their mark", async ({ page, gm }) => {
    await cspMark(page, gm);
    const before = await targetBackground(page);
    expect(before).not.toBe(GREEN);

    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);
    expect(await previewStyles(page)).toEqual(["M-1/1"]);
    expect(await previewStyleElements(page)).toEqual([]);

    // The script comes from the gmark origin, which the policy allows.
    const p = propose(gm, "M-1", "rename", {
      script:
        'document.getElementById("target").textContent = "Go Pro"; document.querySelector("main").insertAdjacentHTML("beforeend", "<p id=\\"added\\">Now <b>cheaper</b></p>");'
    });
    expect(p.guid).toMatch(GUID);
    await expect(page.locator("#target")).toHaveText("Go Pro", { timeout: 3000 });
    await expect(page.locator("#added")).toHaveText("Now cheaper");
    expect(await targetBackground(page)).toBe(GREEN);
    await expect(message(page)).toBeHidden();
    // The script element is gone once the script has run.
    expect(await page.locator("script[src*='/preview/']").count()).toBe(0);

    await openMenu(page);
    await bin(page).click();
    await bin(page).click();
    await waitIdle(page);
    await expect(badges(page)).toHaveCount(0);
    expect(await previewStyles(page)).toEqual([]);
    expect(await targetBackground(page)).toBe(before);
    await expect(message(page)).toHaveText("reload to remove the preview of M-1");
    expect((await fetch(`${gm.base}/preview/${p.guid}.js`)).status).toBe(404);
  });

  test("on a strict-CSP page, CSS and script previews apply in proposal order, each once, live and after a reload", async ({ page, gm }) => {
    // Delay the first script, so a later one would run first if the overlay
    // did not wait.
    let first = true;
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/preview/`),
      async (r) => {
        if (first) {
          first = false;
          await new Promise((resolve) => setTimeout(resolve, 800));
        }
        await r.continue().catch(() => {});
      }
    );
    await cspMark(page, gm);
    const log = (entry) => `window.gmRuns = (window.gmRuns || []).concat(${entry});`;
    const background = 'getComputedStyle(document.getElementById("target")).backgroundColor';
    const proposeAll = () => {
      propose(gm, "M-1", "a", { script: log('"a"') });
      propose(gm, "M-1", "green", { css: "#target { background: green; }" });
      propose(gm, "M-1", "b", { script: log(`"b " + ${background}`) });
      propose(gm, "M-1", "red", { css: "#target { background: red; }" });
      propose(gm, "M-1", "c", { script: log(`"c " + ${background}`) });
    };
    const want = ["a", `b ${GREEN}`, `c ${PREVIEW_RED}`];
    const check = async () => {
      await expect.poll(() => page.evaluate(() => window.gmRuns), { timeout: 5000 }).toEqual(want);
      expect(await previewStyles(page)).toEqual(["M-1/2", "M-1/4"]);
      await page.waitForTimeout(2500);
      expect(await page.evaluate(() => window.gmRuns)).toEqual(want);
      await expect(message(page)).toBeHidden();
    };

    proposeAll();
    await check();
    first = true;
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await check();
  });

  test("a script that cannot be loaded or throws shows a message, and later previews still apply in order", async ({ page, gm }) => {
    const warnings = [];
    page.on("console", (m) => m.type() === "warning" && warnings.push(m.text()));
    let missing = "";
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/preview/`),
      (r) => (missing && r.request().url().includes(missing) ? r.fulfill({ status: 404, body: "" }) : r.continue())
    );
    await cspMark(page, gm);
    const log = (entry) => `window.gmRuns = (window.gmRuns || []).concat(${JSON.stringify(entry)});`;
    missing = propose(gm, "M-1", "gone", { script: log("gone") }).guid;
    propose(gm, "M-1", "syntax", { script: "this is not javascript" });
    propose(gm, "M-1", "throws", { script: log("throws") + "throw new Error('boom');" });
    propose(gm, "M-1", "fine", { css: "#target { background: green; }", script: log("fine") });

    await expect.poll(() => page.evaluate(() => window.gmRuns), { timeout: 5000 }).toEqual(["throws", "fine"]);
    expect(await targetBackground(page)).toBe(GREEN);
    for (const k of [1, 2, 3]) {
      expect(warnings.some((w) => w.startsWith(`gmark: preview M-1/${k} failed`))).toBe(true);
    }
    expect(warnings.some((w) => w.startsWith("gmark: preview M-1/4 failed"))).toBe(false);
    expect(await page.locator("script[src*='/preview/']").count()).toBe(0);

    // The overlay keeps working.
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmRuns)).toEqual(["throws", "fine"]);
    await openMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveCount(4);
  });

  test("an older script preview without a guid gets one stored when listed, and runs on a strict-CSP page", async ({ page, gm }) => {
    await cspMark(page, gm);
    const file = path.join(gm.dataDir, "marks", "M-1", "preview-1.json");
    fs.mkdirSync(path.dirname(file), { recursive: true });
    const old = {
      schema_version: 1,
      number: 1,
      order: 1,
      created_at: "2026-12-23T10:00:00Z",
      summary: "old",
      css: "",
      script: 'document.getElementById("target").textContent = "Go Pro";'
    };
    fs.writeFileSync(file, JSON.stringify(old));
    await expect(page.locator("#target")).toHaveText("Go Pro", { timeout: 3000 });
    const stored = JSON.parse(fs.readFileSync(file, "utf8"));
    expect(stored.guid).toMatch(GUID);
    expect(stored).toMatchObject(old);
  });

  test("preview scripts are served without token or origin, and not after their mark is deleted", async ({ page, gm }) => {
    await savedMark(page, gm);
    const url = gm.marks()[0].url;
    const p = propose(gm, "M-1", "hi", { script: "window.gmHi = 1;" });
    expect(p.guid).toMatch(GUID);

    // Node's fetch sends neither an Origin nor a token header here.
    const script = await fetch(`${gm.base}/preview/${p.guid}.js`);
    expect(script.status).toBe(200);
    expect(script.headers.get("content-type")).toBe("text/javascript; charset=utf-8");
    expect(script.headers.get("cache-control")).toBe("no-store");
    expect(await script.text()).toContain("window.gmHi = 1;");

    // The listing carries the guid; the token is still required there.
    expect((await fetch(`${gm.base}/marks?url=${encodeURIComponent(url)}`, { headers: { Origin: gm.origin } })).status).toBe(401);
    const list = await fetch(`${gm.base}/marks?url=${encodeURIComponent(url)}`, {
      headers: { Origin: gm.origin, "X-Gmark-Token": gm.token }
    });
    expect((await list.json())[0].previews[0].guid).toBe(p.guid);

    gm.mcp("delete_mark", { id: "M-1" });
    expect((await fetch(`${gm.base}/preview/${p.guid}.js`)).status).toBe(404);
  });

  test("without constructed style sheets, previews fall back to <style> elements at the end of the head", async ({ page, gm }) => {
    await page.addInitScript(() => delete Document.prototype.adoptedStyleSheets);
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    propose(gm, "M-1", "red", { css: "#target { background: red; }" });
    await expect.poll(() => previewStyleElements(page), { timeout: 3000 }).toEqual(["M-1/1", "M-1/2"]);
    expect(await targetBackground(page)).toBe(PREVIEW_RED);
    expect(await page.evaluate(() => document.head.lastElementChild.getAttribute("data-gmark-preview"))).toBe("M-1/2");

    gm.mcp("delete_mark", { id: "M-1" });
    await expect(badges(page)).toHaveCount(0);
    expect(await previewStyleElements(page)).toEqual([]);
    expect(await targetBackground(page)).not.toBe(PREVIEW_RED);
  });
});

// --- switching previews and outlines from the menu (0002 spec §6.6, §6.8) ---

const eyes = (page) => page.locator(".gmark-eye");
const outlines = (page) => page.locator(".gmark-mark");
const marksLayer = (page) => page.locator(".gmark-marks");
const previewsOff = (page) => page.evaluate(() => JSON.parse(sessionStorage.getItem("gmark.previewsOff") || "{}"));
const NO_SESSION_STORAGE = "script previews can be switched only when this tab can store data";

// iconFit returns a round button's size, shape, and text, and how far its
// icon's shape lies from the button's centre.
function iconFit(locator) {
  return locator.evaluate((el) => {
    const b = el.getBoundingClientRect();
    const svg = el.querySelector("svg");
    const shape = svg.firstElementChild.getBoundingClientRect();
    const s = getComputedStyle(el);
    return {
      width: b.width,
      height: b.height,
      radius: s.borderTopLeftRadius,
      display: s.display,
      text: el.textContent,
      hidden: svg.getAttribute("aria-hidden"),
      shape: svg.firstElementChild.nodeName,
      d: svg.firstElementChild.getAttribute("d"),
      dx: shape.x + shape.width / 2 - (b.x + b.width / 2),
      dy: shape.y + shape.height / 2 - (b.y + b.height / 2)
    };
  });
}

function expectCentred(fit) {
  expect(Math.abs(fit.dx)).toBeLessThanOrEqual(0.5);
  expect(Math.abs(fit.dy)).toBeLessThanOrEqual(0.5);
}

// recordViolations collects the page's Content-Security-Policy violations.
function recordViolations(page) {
  return page.addInitScript(() => {
    window.gmViolations = [];
    document.addEventListener("securitypolicyviolation", (e) => {
      window.gmViolations.push(`${e.effectiveDirective} ${e.blockedURI}`);
    });
  });
}

test.describe("switching previews and outlines", () => {
  test("each preview row has a centred round eye that switches a CSS preview off and on at once, in order", async ({ page, gm }) => {
    await savedMark(page, gm);
    await page.evaluate(() => (window.sameLoad = true));
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    propose(gm, "M-1", "red", { css: "#target { background: red; }" });
    propose(gm, "M-1", "red text", { css: "#target { color: red; }" });
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-1/1", "M-1/2", "M-1/3"]);
    await openMenu(page);
    await expect(panel(page).locator(".gmark-list li")).toHaveText(["1. green", "2. red", "3. red text"]);
    await expect(eyes(page)).toHaveCount(3);
    for (const k of [1, 2, 3]) {
      await expect(eyes(page).nth(k - 1)).toHaveAccessibleName(`gmark: hide preview ${k} of M-1`);
      await expect(eyes(page).nth(k - 1)).toHaveAttribute("aria-pressed", "false");
    }
    const on = await iconFit(eyes(page).nth(1));
    // The same circle as the play button; as a flex item of its row, its
    // inline-flex is computed as flex.
    expect(on).toMatchObject({ width: 32, height: 32, radius: "50%", display: "flex", text: "", hidden: "true", shape: "path" });
    expect(on.d).not.toContain("M3 3l18 18");
    expectCentred(on);

    // Off: only that preview's style leaves, and nothing reaches the page.
    await eyes(page).nth(1).click();
    await expect(eyes(page).nth(1)).toHaveAttribute("aria-pressed", "true");
    await expect(eyes(page).nth(1)).toHaveAccessibleName("gmark: show preview 2 of M-1");
    expect(await previewStyles(page)).toEqual(["M-1/1", "M-1/3"]);
    expect(await targetBackground(page)).toBe(GREEN);
    expect(await previewsOff(page)).toEqual({ "M-1:2": gm.url() });
    const off = await iconFit(eyes(page).nth(1));
    expect(off.d).toContain("M3 3l18 18");
    expectCentred(off);
    expect(await look(eyes(page).nth(1))).toMatchObject({ borderStyle: "dashed", color: "rgb(140, 149, 159)" });
    expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);

    // Polls and a new proposal do not switch it back on.
    propose(gm, "M-1", "blue text", { css: "#target { color: blue; }" });
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-1/1", "M-1/3", "M-1/4"]);
    await page.waitForTimeout(2500);
    expect(await previewStyles(page)).toEqual(["M-1/1", "M-1/3", "M-1/4"]);
    await expect(eyes(page)).toHaveCount(4);
    await expect(eyes(page).nth(1)).toHaveAttribute("aria-pressed", "true");

    // On again, it goes back to its place in the proposal order.
    await eyes(page).nth(1).click();
    await expect(eyes(page).nth(1)).toHaveAttribute("aria-pressed", "false");
    expect(await previewStyles(page)).toEqual(["M-1/1", "M-1/2", "M-1/3", "M-1/4"]);
    expect(await targetBackground(page)).toBe(PREVIEW_RED);
    expect(await previewsOff(page)).toEqual({});
    expect(await page.evaluate(() => window.sameLoad)).toBe(true);

    // A preview switched off stays off after a reload of the tab.
    await eyes(page).nth(0).click();
    expect(await previewStyles(page)).toEqual(["M-1/2", "M-1/3", "M-1/4"]);
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await expect.poll(() => previewStyles(page)).toEqual(["M-1/2", "M-1/3", "M-1/4"]);
    await openMenu(page);
    await expect(eyes(page).nth(0)).toHaveAttribute("aria-pressed", "true");
    // Switched on after the reload, it is applied for the first time, in order.
    await eyes(page).nth(0).click();
    expect(await previewStyles(page)).toEqual(["M-1/1", "M-1/2", "M-1/3", "M-1/4"]);
    await eyes(page).nth(2).click();
    expect(await previewsOff(page)).toEqual({ "M-1:3": gm.url() });

    // Deleting the mark forgets its switched-off previews.
    await bin(page).click();
    await bin(page).click();
    await waitIdle(page);
    expect(await previewsOff(page)).toEqual({});
  });

  test("a CSS preview switched back on returns to its place without moving the page's own sheets", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    propose(gm, "M-1", "red", { css: "#target { background: red; }" });
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-1/1", "M-1/2"]);
    const BLUE = "rgb(0, 0, 255)";
    await page.evaluate(() => {
      const host = new CSSStyleSheet();
      host.replaceSync("#target { background: blue; }");
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, host];
    });
    const sheets = () => page.evaluate(() => document.adoptedStyleSheets.map((s) => s.gmarkPreview || "host"));
    expect(await sheets()).toEqual(["M-1/1", "M-1/2", "host"]);
    expect(await targetBackground(page)).toBe(BLUE);
    await openMenu(page);

    for (const k of [1, 0]) {
      await eyes(page).nth(k).click();
      await expect(eyes(page).nth(k)).toHaveAttribute("aria-pressed", "true");
      await eyes(page).nth(k).click();
      await expect(eyes(page).nth(k)).toHaveAttribute("aria-pressed", "false");
      expect(await sheets()).toEqual(["M-1/1", "M-1/2", "host"]);
      expect(await targetBackground(page)).toBe(BLUE);
    }
  });

  test("a CSS preview switched on while a script preview loads keeps its place when the batch goes on", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "slow", { script: "window.gmSlowRan = true;" });
    propose(gm, "M-1", "red", { css: "#target { background: red; }" });
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-1/2", "M-1/3"]);
    await openMenu(page);
    await eyes(page).nth(2).click();
    expect(await previewStyles(page)).toEqual(["M-1/2"]);
    await page.keyboard.press("Escape");
    await waitIdle(page);

    // Hold the script, so the batch after the reload waits before preview 2.
    let release;
    const held = new Promise((resolve) => (release = resolve));
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/preview/`),
      async (r) => {
        await held;
        await r.continue().catch(() => {});
      }
    );
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.reload()]);
    await openMenu(page);
    await eyes(page).nth(2).click();
    await expect(eyes(page).nth(2)).toHaveAttribute("aria-pressed", "false");
    expect(await previewStyles(page)).toEqual(["M-1/3"]);
    expect(await page.evaluate(() => window.gmSlowRan)).toBeUndefined();

    release();
    await expect.poll(() => page.evaluate(() => window.gmSlowRan), { timeout: 5000 }).toBe(true);
    await expect.poll(() => previewStyles(page)).toEqual(["M-1/2", "M-1/3"]);
    expect(await targetBackground(page)).toBe(GREEN);
  });

  test("a mark deleted through MCP forgets its switched-off previews", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-1/1"]);
    await openMenu(page);
    await eyes(page).click();
    expect(await previewsOff(page)).toEqual({ "M-1:1": gm.url() });
    await page.keyboard.press("Escape");
    await waitIdle(page);
    gm.mcp("delete_mark", { id: "M-1" });
    await expect(badges(page)).toHaveCount(0);
    await expect.poll(() => previewsOff(page)).toEqual({});
  });

  test("on a strict-CSP page, switching a script preview off or on reloads the page, and the choice lasts", async ({ page, gm }) => {
    await recordViolations(page);
    await savedMark(page, gm, false, "strict.html");
    const log = (entry) => `window.gmRuns = (window.gmRuns || []).concat(${JSON.stringify(entry)});`;
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    propose(gm, "M-1", "rename", { script: log("rename") + 'document.getElementById("target").textContent = "Go Pro";' });
    await expect(page.locator("#target")).toHaveText("Go Pro", { timeout: 3000 });
    await openMenu(page);
    await expect(eyes(page)).toHaveCount(2);
    expectCentred(await iconFit(eyes(page).nth(1)));
    expect(await page.evaluate(() => window.gmViolations)).toEqual([]);

    // Off: the page reloads, and the script does not run again.
    await Promise.all([page.waitForEvent("load"), eyes(page).nth(1).click()]);
    await expect(badges(page)).toHaveText(["1"]);
    await expect.poll(() => targetBackground(page)).toBe(GREEN);
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmRuns)).toBeUndefined();
    await expect(page.locator("#target")).toHaveText("Choose Pro");
    expect(await previewsOff(page)).toEqual({ "M-1:2": gm.url("strict.html") });
    await openMenu(page);
    await expect(eyes(page).nth(1)).toHaveAttribute("aria-pressed", "true");
    await expect(eyes(page).nth(1)).toHaveAccessibleName("gmark: show preview 2 of M-1");
    await expect(eyes(page).nth(0)).toHaveAttribute("aria-pressed", "false");
    expectCentred(await iconFit(eyes(page).nth(1)));

    // The open menu hides the outlines under the strict policy too.
    await expect(outlines(page)).toBeHidden();
    await expect(badges(page)).toBeHidden();
    expect(await page.evaluate(() => window.gmViolations)).toEqual([]);

    // On again: the page reloads and the script runs once.
    await Promise.all([page.waitForEvent("load"), eyes(page).nth(1).click()]);
    await expect(page.locator("#target")).toHaveText("Go Pro", { timeout: 3000 });
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmRuns)).toEqual(["rename"]);
    expect(await targetBackground(page)).toBe(GREEN);
    expect(await previewsOff(page)).toEqual({});
    expect(await page.evaluate(() => window.gmViolations)).toEqual([]);
  });

  test("without sessionStorage, CSS previews still switch for this page load, and script previews say why they cannot", async ({ page, gm }) => {
    await page.addInitScript(() => {
      Object.defineProperty(window, "sessionStorage", {
        configurable: true,
        get() {
          throw new DOMException("blocked", "SecurityError");
        }
      });
    });
    await savedMark(page, gm);
    const log = (entry) => `window.gmRuns = (window.gmRuns || []).concat(${JSON.stringify(entry)});`;
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    propose(gm, "M-1", "script", { script: log("s") });
    await expect.poll(() => page.evaluate(() => window.gmRuns), { timeout: 3000 }).toEqual(["s"]);
    await page.evaluate(() => (window.sameLoad = true));
    await openMenu(page);

    await eyes(page).nth(0).click();
    await expect(eyes(page).nth(0)).toHaveAttribute("aria-pressed", "true");
    expect(await previewStyles(page)).toEqual([]);
    await page.waitForTimeout(2500);
    expect(await previewStyles(page)).toEqual([]);

    await eyes(page).nth(1).click();
    await expect(message(page)).toHaveText(NO_SESSION_STORAGE);
    await expect(eyes(page).nth(1)).toHaveAttribute("aria-pressed", "false");
    await page.waitForTimeout(500);
    expect(await page.evaluate(() => window.sameLoad)).toBe(true);
  });

  test("an open menu hides every mark outline and badge, and closing it shows them again", async ({ page, gm }) => {
    await twoMarks(page, gm);
    const expectShown = async (n) => {
      await expect(outlines(page)).toHaveCount(n);
      await expect(badges(page)).toHaveCount(n);
      for (let i = 0; i < n; i++) {
        await expect(outlines(page).nth(i)).toBeVisible();
        await expect(badges(page).nth(i)).toBeVisible();
      }
    };
    const expectHidden = async () => {
      for (const n of [0, 1]) {
        await expect(outlines(page).nth(n)).toBeHidden();
        await expect(badges(page).nth(n)).toBeHidden();
      }
    };
    await expectShown(2);

    // There is no button for it: the header holds just record, bin, and close.
    await openMenu(page);
    await expectHidden();
    await expect(page.locator(".gmark-outlines")).toHaveCount(0);
    expect(await panel(page).locator(".gmark-tools > *").evaluateAll((els) => els.map((e) => e.className))).toEqual([
      "gmark-tool gmark-mrecord",
      "gmark-tool gmark-bin",
      "gmark-tool gmark-close"
    ]);
    // Taps inside the menu leave them hidden.
    await panel(page).locator(".gmark-title").click();
    await expectHidden();
    expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);

    // However the menu closes, they come back.
    const closers = [
      () => page.keyboard.press("Escape"),
      () => closeButton(page).click(),
      async () => page.mouse.click(...Object.values(await center(page, "#target")))
    ];
    for (const close of closers) {
      await close();
      await waitIdle(page);
      await expectShown(2);
      await openMenu(page, false, 1);
      await expectHidden();
    }

    // Its mark deleted through MCP: the other mark shows again.
    await page.keyboard.press("Escape");
    await waitIdle(page);
    await openMenu(page, false, 0);
    await expectHidden();
    gm.mcp("delete_mark", { id: "M-1" });
    await waitIdle(page);
    await expect(badges(page)).toHaveText(["2"]);
    await expectShown(1);

    // Deleted from its own menu: the layer of marks is shown again, empty.
    await openMenu(page);
    await expect(badges(page)).toBeHidden();
    await expect(marksLayer(page)).toBeHidden();
    await bin(page).click();
    await bin(page).click();
    await waitIdle(page);
    await expect(badges(page)).toHaveCount(0);
    await expect(marksLayer(page)).toBeVisible();

    // The corner stays a lone "+".
    await expect(button(page)).toHaveText("+");
    await expect(page.locator(".gmark-control")).toHaveCount(3);
    await expect(page.locator(".gmark-control:visible")).toHaveCount(1);
  });

  test.describe("touch", () => {
    test.use(MOBILE);

    test("taps on the eye do not reach the page, and outlines hide while the menu is open", async ({ page, gm }) => {
      await savedMark(page, gm, true);
      propose(gm, "M-1", "green", { css: "#target { background: green; }" });
      await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);
      await openMenu(page, true);
      await expect(outlines(page)).toBeHidden();
      await expect(badges(page)).toBeHidden();
      await eyes(page).tap();
      await expect(eyes(page)).toHaveAttribute("aria-pressed", "true");
      expect(await targetBackground(page)).not.toBe(GREEN);
      await eyes(page).tap();
      await expect.poll(() => targetBackground(page)).toBe(GREEN);
      await expect(outlines(page)).toBeHidden();
      expect(await page.evaluate(() => [window.targetClicks, window.pageEvents])).toEqual([0, []]);
      expect(await overlayState(page)).toBe("menu");

      // A tap outside the menu closes it and shows the outline again.
      const c = await center(page, "#target");
      await page.touchscreen.tap(c.x, c.y);
      await waitIdle(page);
      await expect(outlines(page)).toBeVisible();
      await expect(badges(page)).toBeVisible();
    });
  });
});

test.describe("polling", () => {
  test("polls every 2 seconds while visible, and stops while the page is hidden", async ({ page, gm }) => {
    const lists = [];
    page.on("request", (r) => r.method() === "GET" && r.url().startsWith(`${gm.base}/marks?`) && lists.push(r));
    await open(page, gm);
    await page.waitForTimeout(4500);
    expect(lists.length).toBeGreaterThanOrEqual(3); // the load and two polls

    await setVisible(page, false);
    await page.waitForTimeout(300); // a poll already sent may still finish
    const hidden = lists.length;
    await page.waitForTimeout(4500);
    expect(lists.length).toBe(hidden);

    // Showing the page polls at once.
    await setVisible(page, true);
    await expect.poll(() => lists.length, { timeout: 1000 }).toBeGreaterThan(hidden);
  });

  test("a slow first load is not overtaken by polls, and its previews apply", async ({ context, gm }) => {
    await savedMark(await context.newPage(), gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    const page = await context.newPage();
    const lists = trackLists(page, gm);
    const hold = await holdNextList(page, gm);
    await page.goto(gm.url("index.html", gm.token));
    await hold.held;
    await page.waitForTimeout(4500); // two poll intervals
    expect(lists.sent).toBe(1);
    hold.release();
    await expect.poll(() => targetBackground(page)).toBe(GREEN);
    await expect(badges(page)).toHaveText(["1"]);
    expect(lists.maxInFlight).toBe(1);
  });

  test("a load answered after client-side navigation does not apply the old page's previews", async ({ context, gm }) => {
    await savedMark(await context.newPage(), gm);
    propose(gm, "M-1", "green", {
      css: "#target { background: green; }",
      script: "window.gmRuns = (window.gmRuns || 0) + 1;"
    });
    const page = await context.newPage();
    const hold = await holdNextList(page, gm);
    await page.goto(gm.url("index.html", gm.token));
    await hold.held;
    await page.evaluate(() => history.pushState(null, "", "/other.html"));
    hold.release();
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmRuns)).toBeUndefined();
    expect(await previewStyles(page)).toEqual([]);
    await expect(badges(page)).toHaveCount(0);

    // Back on the mark's page, the next poll applies its previews.
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    await expect.poll(() => page.evaluate(() => window.gmRuns), { timeout: 3000 }).toBe(1);
    expect(await previewStyles(page)).toEqual(["M-1/1"]);
    await expect(badges(page)).toHaveText(["1"]);
  });

  test("a script still downloading when the page navigates does not run on the new page, and runs on return", async ({ page, gm }) => {
    let release;
    const held = new Promise((resolve) => (release = resolve));
    let requested;
    const asked = new Promise((resolve) => (requested = resolve));
    let hold = true;
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/preview/`),
      async (r) => {
        if (hold) {
          hold = false;
          requested();
          await held;
        }
        await r.continue().catch(() => {});
      }
    );
    await savedMark(page, gm);
    propose(gm, "M-1", "green", {
      css: "#target { background: green; }",
      script: "window.gmRuns = (window.gmRuns || []).concat(location.pathname);"
    });
    await asked;
    await page.evaluate(() => history.pushState(null, "", "/other.html"));
    release();
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmRuns)).toBeUndefined();
    expect(await previewStyles(page)).toEqual([]);
    expect(await page.locator("script[src*='/preview/']").count()).toBe(0);
    await expect(message(page)).toBeHidden();

    // Back on the mark's page, the next load applies the preview once.
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    await expect.poll(() => page.evaluate(() => window.gmRuns), { timeout: 3000 }).toEqual(["/index.html"]);
    expect(await previewStyles(page)).toEqual(["M-1/1"]);
    expect(await targetBackground(page)).toBe(GREEN);
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmRuns)).toEqual(["/index.html"]);
    await expect(message(page)).toBeHidden();
  });

  test("previews hide on another page and come back in order on return, without a reload", async ({ page, gm }) => {
    await twoMarks(page, gm);
    propose(gm, "M-2", "green", {
      css: "#target { background: green; }",
      script: "window.gmRuns = (window.gmRuns || 0) + 1;"
    });
    propose(gm, "M-1", "red", { css: "#target { background: red; }" });
    await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(PREVIEW_RED);
    expect(await previewStyles(page)).toEqual(["M-2/1", "M-1/1"]);
    await page.evaluate(() => (window.sameLoad = true));

    // Page B: a poll for B hides A's marks and previews without deleting them.
    await page.evaluate(() => history.pushState(null, "", "/other.html"));
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual([]);
    await expect(badges(page)).toHaveCount(0);
    await page.waitForTimeout(2500);
    await expect(message(page)).toBeHidden();

    // Back on A, the styles return in proposal order and scripts do not rerun.
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-2/1", "M-1/1"]);
    expect(await targetBackground(page)).toBe(PREVIEW_RED);
    await expect(badges(page)).toHaveText(["1", "2"]);
    expect(await page.evaluate(() => [window.gmRuns, window.sameLoad])).toEqual([1, true]);

    // The previews are still removed when their mark is deleted.
    gm.mcp("delete_mark", { id: "M-1" });
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-2/1"]);
    expect(await targetBackground(page)).toBe(GREEN);
  });

  test("a style removed by a later proposal's script stays removed through polls and navigation", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);
    propose(gm, "M-1", "undo green", {
      script:
        'window.gmRuns = (window.gmRuns || 0) + 1; document.adoptedStyleSheets = document.adoptedStyleSheets.filter((s) => s.gmarkPreview !== "M-1/1");'
    });
    await expect.poll(() => page.evaluate(() => window.gmRuns), { timeout: 3000 }).toBe(1);
    expect(await previewStyles(page)).toEqual([]);
    expect(await targetBackground(page)).toBe(WHITE);

    // Later polls on the same page keep the script's change.
    await page.waitForTimeout(4500);
    expect(await previewStyles(page)).toEqual([]);
    expect(await targetBackground(page)).toBe(WHITE);

    // So does a trip to another page and back.
    await page.evaluate(() => history.pushState(null, "", "/other.html"));
    await page.waitForTimeout(2500);
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    await expect(badges(page)).toHaveText(["1"], { timeout: 3000 });
    await page.waitForTimeout(2500);
    expect(await previewStyles(page)).toEqual([]);
    expect(await targetBackground(page)).toBe(WHITE);
    expect(await page.evaluate(() => window.gmRuns)).toBe(1);
  });

  for (const failure of ["a 500", "a network error"]) {
    test(`previews and marks leave with the page even when the next page's marks fail to load with ${failure}`, async ({ page, gm }) => {
      await twoMarks(page, gm);
      propose(gm, "M-2", "green", {
        css: "#target { background: green; }",
        script: "window.gmRuns = (window.gmRuns || 0) + 1;"
      });
      propose(gm, "M-1", "red", { css: "#target { background: red; }" });
      await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(PREVIEW_RED);

      let failing = true;
      await page.route(
        (url) => url.href.startsWith(`${gm.base}/marks?`),
        (r) => {
          if (!failing || r.request().method() !== "GET") return r.continue();
          return failure === "a 500" ? r.fulfill({ status: 500, body: "" }) : r.abort();
        }
      );
      await page.evaluate(() => history.pushState(null, "", "/other.html"));
      expect(await previewStyles(page)).toEqual([]);
      expect(await targetBackground(page)).toBe(WHITE);
      await expect(badges(page)).toHaveCount(0);
      await page.waitForTimeout(2500);
      expect(await previewStyles(page)).toEqual([]);
      await expect(badges(page)).toHaveCount(0);

      // Back on A, once the server answers again, everything returns in
      // order, and the script does not rerun.
      failing = false;
      await page.evaluate(() => history.pushState(null, "", "/index.html"));
      await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-2/1", "M-1/1"]);
      expect(await targetBackground(page)).toBe(PREVIEW_RED);
      await expect(badges(page)).toHaveText(["1", "2"]);
      expect(await page.evaluate(() => window.gmRuns)).toBe(1);
    });
  }

  test("a load for another page answered after returning does not remove the page's previews", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);

    const hold = await holdNextList(page, gm);
    await page.evaluate(() => history.pushState(null, "", "/other.html"));
    await hold.held;
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    hold.release();
    await page.waitForTimeout(2500);
    expect(await previewStyles(page)).toEqual(["M-1/1"]);
    expect(await targetBackground(page)).toBe(GREEN);
    await expect(badges(page)).toHaveText(["1"]);
  });

  test("a preview script that navigates stops the batch until the page is back", async ({ context, gm }) => {
    await savedMark(await context.newPage(), gm);
    propose(gm, "M-1", "leave", {
      script: 'window.gmFirst = (window.gmFirst || 0) + 1; history.pushState(null, "", "/other.html");'
    });
    propose(gm, "M-1", "green", {
      css: "#target { background: green; }",
      script: "window.gmSecond = (window.gmSecond || 0) + 1;"
    });
    const page = await context.newPage();
    await Promise.all([page.waitForResponse(isMarksList(gm)), page.goto(gm.url("index.html", gm.token))]);
    await expect.poll(() => page.evaluate(() => window.gmFirst)).toBe(1);
    expect(await page.evaluate(() => location.pathname)).toBe("/other.html");
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmSecond)).toBeUndefined();
    expect(await previewStyles(page)).toEqual([]);
    await expect(badges(page)).toHaveCount(0);

    // Back on A, the second proposal applies once and the first does not rerun.
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    await expect.poll(() => page.evaluate(() => window.gmSecond), { timeout: 3000 }).toBe(1);
    expect(await previewStyles(page)).toEqual(["M-1/2"]);
    expect(await targetBackground(page)).toBe(GREEN);
    await expect(badges(page)).toHaveText(["1"]);
    expect(await page.evaluate(() => window.gmFirst)).toBe(1);
  });

  test("a 401 for a page left behind does not clear the token or turn the overlay off", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);

    // Hold the next load for A and answer it with a 401 once the page is on B.
    let release;
    let onHeld;
    const released = new Promise((resolve) => (release = resolve));
    const held = new Promise((resolve) => (onHeld = resolve));
    let holding = false;
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/marks?`),
      async (r) => {
        if (r.request().method() !== "GET" || holding) return r.continue();
        holding = true;
        onHeld();
        await released;
        await r.fulfill({ status: 401, body: "" }).catch(() => {});
      }
    );
    await held;
    await page.evaluate(() => history.pushState(null, "", "/other.html"));
    const late = page.waitForResponse((r) => isMarksList(gm)(r) && r.status() === 401);
    release();
    await late;
    await page.waitForTimeout(2500);
    expect(await storedToken(page)).toBe(gm.token);
    await expect(button(page)).toBeVisible();

    // Back on A, the mark and its preview return without a reload.
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    await expect.poll(() => previewStyles(page), { timeout: 3000 }).toEqual(["M-1/1"]);
    expect(await targetBackground(page)).toBe(GREEN);
    await expect(badges(page)).toHaveText(["1"]);
  });

  test("a load held across a trip away and back does not apply a preview of a mark deleted meanwhile", async ({ page, gm }) => {
    await savedMark(page, gm);
    // Hold the first reply that holds the proposal. Only one load is in
    // flight at a time, so no other reply can apply it first.
    let release;
    let onHeld;
    const released = new Promise((resolve) => (release = resolve));
    const held = new Promise((resolve) => (onHeld = resolve));
    let holding = false;
    await page.route(
      (url) => url.href.startsWith(`${gm.base}/marks?`),
      async (r) => {
        if (r.request().method() !== "GET") return r.continue();
        const response = await r.fetch();
        if (!holding && (await response.text()).includes("gmStale")) {
          holding = true;
          onHeld();
          await released;
        }
        await r.fulfill({ response }).catch(() => {});
      }
    );
    propose(gm, "M-1", "stale", {
      css: "#target { background: green; }",
      script: "window.gmStale = true;"
    });
    await held;

    await page.evaluate(() => history.pushState(null, "", "/other.html"));
    gm.mcp("delete_mark", { id: "M-1" });
    await page.evaluate(() => history.pushState(null, "", "/index.html"));
    release();
    await page.waitForTimeout(2500);
    expect(await page.evaluate(() => window.gmStale)).toBeUndefined();
    expect(await previewStyles(page)).toEqual([]);
    await expect(badges(page)).toHaveCount(0);
  });

  test("the reload after a save waits for a slow load, then shows the new mark", async ({ page, gm }) => {
    await open(page, gm);
    const lists = trackLists(page, gm);
    const { held, release } = await holdReloadAfterSave(page, gm);
    await arm(page);
    const c = await center(page, "#target");
    await page.mouse.click(c.x, c.y);
    await confirm(page);
    await held;
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    const sent = lists.sent;
    await page.waitForTimeout(4500);
    expect(lists.sent).toBe(sent);
    release();
    await expect.poll(() => targetBackground(page), { timeout: 3000 }).toBe(GREEN);
    await expect(badges(page)).toHaveText(["1"]);
    expect(lists.maxInFlight).toBe(1);
  });

  test("a mark deleted through MCP disappears without a reload, with its previews", async ({ page, gm }) => {
    await savedMark(page, gm);
    propose(gm, "M-1", "green", { css: "#target { background: green; }" });
    await expect.poll(() => targetBackground(page)).toBe(GREEN);
    await page.evaluate(() => (window.sameLoad = true));

    gm.mcp("delete_mark", { id: "M-1" });
    await expect(badges(page)).toHaveCount(0);
    expect(await previewStyles(page)).toEqual([]);
    expect(await targetBackground(page)).not.toBe(GREEN);
    expect(await page.evaluate(() => window.sameLoad)).toBe(true);
  });

  test("a mark saved elsewhere appears without a reload", async ({ page, context, gm }) => {
    await open(page, gm);
    const other = await context.newPage();
    await savedMark(other, gm);
    await expect(badges(page)).toHaveText(["1"]);
  });
});

test.describe("recording interrupted by a poll", () => {
  test("deleting the mark through MCP while recording in its menu stops the recording and uploads nothing", async ({ page, gm }) => {
    await trackMedia(page);
    await savedMark(page, gm);
    await openMenu(page);
    const uploads = [];
    page.on("request", (r) => r.method() === "POST" && r.url().startsWith(`${gm.base}/marks/`) && uploads.push(r));
    await menuRecord(page).click();
    await expect.poll(() => page.evaluate(() => window.gmRecorders)).toBe(1);

    gm.mcp("delete_mark", { id: "M-1" });
    await waitIdle(page);
    await expect(panel(page)).toBeHidden();
    expect(await trackStates(page)).toEqual(["ended"]);
    await page.waitForTimeout(300);
    expect(uploads).toHaveLength(0);
    await expect(badges(page)).toHaveCount(0);
  });

  test("rotating the token while recording on a draft turns the overlay off at the next poll", async ({ page, gm }) => {
    await trackMedia(page);
    const sent = posts(page, gm);
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect.poll(() => page.evaluate(() => window.gmRecorders)).toBe(1);

    gm.rotate();
    await expect.poll(() => overlayState(page)).toBe("none");
    expect(await trackStates(page)).toEqual(["ended"]);
    await page.waitForTimeout(300);
    expect(sent).toHaveLength(0);
    expect(gm.entries()).toEqual([]);
  });

  test("a microphone request answered after the menu's mark was deleted starts no recording", async ({ page, gm }) => {
    await trackMedia(page, { hold: true });
    await savedMark(page, gm);
    await openMenu(page);
    await menuRecord(page).click();
    await expect.poll(() => overlayState(page)).toBe("menu-recording");

    gm.mcp("delete_mark", { id: "M-1" });
    await waitIdle(page);
    await page.evaluate(() => window.gmRelease());
    await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBe(1);
    await expect.poll(() => trackStates(page)).toEqual(["ended"]);
    expect(await page.evaluate(() => window.gmRecorders)).toBe(0);
  });

  test("a microphone request answered after a poll turned the overlay off starts no recording", async ({ page, gm }) => {
    await trackMedia(page, { hold: true });
    await draftOnTarget(page, gm);
    await recordButton(page).click();
    await expect.poll(() => overlayState(page)).toBe("recording");

    gm.rotate();
    await expect.poll(() => overlayState(page)).toBe("none");
    await page.evaluate(() => window.gmRelease());
    await expect.poll(() => page.evaluate(() => window.gmTracks.length)).toBe(1);
    await expect.poll(() => trackStates(page)).toEqual(["ended"]);
    expect(await page.evaluate(() => window.gmRecorders)).toBe(0);
  });
});

test.describe("box drag and tap regressions", () => {
  test("mouse drag shows the live drag outline and saves a box mark", async ({ page, gm }) => {
    await open(page, gm);
    await arm(page);
    await page.mouse.move(45, 265);
    await page.mouse.down();
    await page.mouse.move(230, 370, { steps: 10 });
    await expect(page.locator(".gmark-drag")).toBeVisible();
    expect(await page.locator(".gmark-drag").boundingBox()).toEqual({ x: 45, y: 265, width: 185, height: 105 });
    await page.mouse.up();
    await expect(page.locator(".gmark-drag")).toBeHidden();
    await confirm(page);
    const [m] = await waitForMarks(gm, 1);
    expect(m.kind).toBe("box");
    expect(m.box.rect).toEqual({ x: 45, y: 265, width: 185, height: 105 });
  });

  test.describe("touch", () => {
    test.use(MOBILE);

    test("touch drag shows the live drag outline and saves a box mark", async ({ page, gm }) => {
      await open(page, gm);
      await arm(page, true);
      const t = await touch(page);
      await t.start(45, 265);
      for (let i = 1; i <= 10; i++) {
        await t.move(45 + ((230 - 45) * i) / 10, 265 + ((370 - 265) * i) / 10);
      }
      await expect(page.locator(".gmark-drag")).toBeVisible();
      expect(await page.locator(".gmark-drag").boundingBox()).toEqual({ x: 45, y: 265, width: 185, height: 105 });
      await t.end();
      await expect(page.locator(".gmark-drag")).toBeHidden();
      await waitDraft(page);
      await expect(draftOutline(page)).toBeVisible();
      await page.waitForTimeout(550);
      await button(page).tap();
      const [m] = await waitForMarks(gm, 1);
      expect(m.kind).toBe("box");
      expect(m.box.rect).toEqual({ x: 45, y: 265, width: 185, height: 105 });
    });

    test("touch tap produces an element draft and saves an element mark", async ({ page, gm }) => {
      await open(page, gm);
      await arm(page, true);
      const c = await center(page, "#target");
      await page.touchscreen.tap(c.x, c.y);
      await waitDraft(page);
      await expect(draftOutline(page)).toBeVisible();
      await button(page).tap();
      const [m] = await waitForMarks(gm, 1);
      expect(m.kind).toBe("element");
      expect(m.element.selector).toBe("#target");
    });
  });
});
