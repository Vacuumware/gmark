package marks

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const elementBody = `{
  "kind": "element",
  "url": "http://localhost:3000/pricing?plan=pro",
  "title": "Pricing",
  "element": {
    "selector": "main > section:nth-of-type(2) > button.primary",
    "tag": "button",
    "text": "Choose Pro",
    "html": "<button class=\"primary\">Choose Pro</button>",
    "html_truncated": false,
    "rect": { "x": 24, "y": 612, "width": 160, "height": 44 }
  },
  "viewport": { "width": 412, "height": 915, "device_pixel_ratio": 2.625, "scroll_x": 0, "scroll_y": 480 },
  "screen": { "width": 412, "height": 915 },
  "user_agent": "Mozilla/5.0 (Linux; Android 15) Chrome/131",
  "client_hints": { "platform": "Android", "mobile": true }
}`

const boxBody = `{
  "kind": "box",
  "url": "https://dev.example.ts.net/",
  "box": {
    "rect": { "x": 20, "y": 600, "width": 370, "height": 180 },
    "elements": [
      { "selector": "h2", "tag": "h2", "text": "Pro", "rect": { "x": 24, "y": 612, "width": 80, "height": 30 } }
    ],
    "elements_truncated": false
  },
  "viewport": { "width": 1280, "height": 800, "device_pixel_ratio": 1, "scroll_x": 0, "scroll_y": 0 },
  "screen": { "width": 1920, "height": 1080 },
  "user_agent": "Mozilla/5.0 Firefox/133"
}`

// edit decodes body into a generic map, applies fn, and re-encodes it.
func edit(t *testing.T, body string, fn func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatal(err)
	}
	fn(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func obj(m map[string]any, path ...string) map[string]any {
	for _, p := range path {
		m = m[p].(map[string]any)
	}
	return m
}

func TestDecodeValidElement(t *testing.T) {
	m, err := Decode([]byte(elementBody))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != KindElement || m.Element == nil || m.Box != nil {
		t.Fatalf("unexpected mark: %+v", m)
	}
	if m.Element.Rect != (Rect{X: 24, Y: 612, Width: 160, Height: 44}) {
		t.Errorf("rect = %+v", m.Element.Rect)
	}
	if m.Viewport.DevicePixelRatio != 2.625 || m.Title != "Pricing" {
		t.Errorf("viewport or title wrong: %+v", m)
	}
	if m.ClientHints == nil || m.ClientHints.Platform != "Android" || !m.ClientHints.Mobile {
		t.Errorf("client hints = %+v", m.ClientHints)
	}
	if m.ID != "" || m.Number != 0 || m.SchemaVersion != 0 || m.CreatedAt != "" {
		t.Errorf("server fields set by Decode: %+v", m)
	}
}

func TestDecodeValidBox(t *testing.T) {
	m, err := Decode([]byte(boxBody))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != KindBox || m.Box == nil || m.Element != nil || len(m.Box.Elements) != 1 {
		t.Fatalf("unexpected mark: %+v", m)
	}
	if m.Title != "" || m.ClientHints != nil {
		t.Errorf("optional fields should be empty: %+v", m)
	}
}

func TestDecodeBoxWithNoElementsKeepsEmptyList(t *testing.T) {
	body := edit(t, boxBody, func(m map[string]any) { obj(m, "box")["elements"] = []any{} })
	m, err := Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(m)
	if !strings.Contains(string(out), `"elements":[]`) {
		t.Errorf("empty elements should encode as [], got %s", out)
	}
}

func TestDecodeRejects(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name string
		base string
		fn   func(m map[string]any)
	}{
		{"unknown top-level field", elementBody, func(m map[string]any) { m["comment"] = "x" }},
		{"unknown nested field", elementBody, func(m map[string]any) { obj(m, "element", "rect")["z"] = 1 }},
		{"unknown box element field", boxBody, func(m map[string]any) {
			m["box"].(map[string]any)["elements"].([]any)[0].(map[string]any)["html"] = "x"
		}},
		{"unknown client hints field", elementBody, func(m map[string]any) { obj(m, "client_hints")["brands"] = []any{} }},
		{"schema_version", elementBody, func(m map[string]any) { m["schema_version"] = 1 }},
		{"id", elementBody, func(m map[string]any) { m["id"] = "M-1" }},
		{"number", elementBody, func(m map[string]any) { m["number"] = 1 }},
		{"created_at", elementBody, func(m map[string]any) { m["created_at"] = "2026-12-22T10:15:30Z" }},
		{"wrong kind", elementBody, func(m map[string]any) { m["kind"] = "area" }},
		{"missing kind", elementBody, func(m map[string]any) { delete(m, "kind") }},
		{"missing element", elementBody, func(m map[string]any) { delete(m, "element") }},
		{"missing box", boxBody, func(m map[string]any) { delete(m, "box") }},
		{"element mark with box", elementBody, func(m map[string]any) {
			m["box"] = map[string]any{"rect": map[string]any{"x": 0, "y": 0, "width": 1, "height": 1}, "elements": []any{}, "elements_truncated": false}
		}},
		{"box mark with element", boxBody, func(m map[string]any) {
			m["element"] = map[string]any{"selector": "a", "tag": "a", "text": "", "html": "", "html_truncated": false,
				"rect": map[string]any{"x": 0, "y": 0, "width": 1, "height": 1}}
		}},
		{"missing url", elementBody, func(m map[string]any) { delete(m, "url") }},
		{"relative url", elementBody, func(m map[string]any) { m["url"] = "/pricing" }},
		{"ftp url", elementBody, func(m map[string]any) { m["url"] = "ftp://localhost/x" }},
		{"url with fragment", elementBody, func(m map[string]any) { m["url"] = "http://localhost:3000/pricing#faq" }},
		{"url with empty fragment", elementBody, func(m map[string]any) { m["url"] = "http://localhost:3000/#" }},
		{"url without host", elementBody, func(m map[string]any) { m["url"] = "http:///x" }},
		{"missing user_agent", elementBody, func(m map[string]any) { delete(m, "user_agent") }},
		{"missing viewport", elementBody, func(m map[string]any) { delete(m, "viewport") }},
		{"missing scroll_y", elementBody, func(m map[string]any) { delete(obj(m, "viewport"), "scroll_y") }},
		{"zero viewport width", elementBody, func(m map[string]any) { obj(m, "viewport")["width"] = 0 }},
		{"zero device pixel ratio", elementBody, func(m map[string]any) { obj(m, "viewport")["device_pixel_ratio"] = 0 }},
		{"missing screen", elementBody, func(m map[string]any) { delete(m, "screen") }},
		{"negative screen height", elementBody, func(m map[string]any) { obj(m, "screen")["height"] = -1 }},
		{"missing selector", elementBody, func(m map[string]any) { delete(obj(m, "element"), "selector") }},
		{"empty tag", elementBody, func(m map[string]any) { obj(m, "element")["tag"] = "" }},
		{"missing text", elementBody, func(m map[string]any) { delete(obj(m, "element"), "text") }},
		{"missing html", elementBody, func(m map[string]any) { delete(obj(m, "element"), "html") }},
		{"missing html_truncated", elementBody, func(m map[string]any) { delete(obj(m, "element"), "html_truncated") }},
		{"missing element rect", elementBody, func(m map[string]any) { delete(obj(m, "element"), "rect") }},
		{"rect missing x", elementBody, func(m map[string]any) { delete(obj(m, "element", "rect"), "x") }},
		{"rect string width", elementBody, func(m map[string]any) { obj(m, "element", "rect")["width"] = "10" }},
		{"rect negative width", elementBody, func(m map[string]any) { obj(m, "element", "rect")["width"] = -1 }},
		{"box rect negative height", boxBody, func(m map[string]any) { obj(m, "box", "rect")["height"] = -0.5 }},
		{"missing box elements", boxBody, func(m map[string]any) { delete(obj(m, "box"), "elements") }},
		{"null box elements", boxBody, func(m map[string]any) { obj(m, "box")["elements"] = nil }},
		{"missing elements_truncated", boxBody, func(m map[string]any) { delete(obj(m, "box"), "elements_truncated") }},
		{"box element missing rect", boxBody, func(m map[string]any) {
			delete(m["box"].(map[string]any)["elements"].([]any)[0].(map[string]any), "rect")
		}},
		{"box element text too long", boxBody, func(m map[string]any) {
			m["box"].(map[string]any)["elements"].([]any)[0].(map[string]any)["text"] = long(MaxTextLength + 1)
		}},
		{"too many box elements", boxBody, func(m map[string]any) {
			el := m["box"].(map[string]any)["elements"].([]any)[0]
			list := make([]any, MaxBoxElements+1)
			for i := range list {
				list[i] = el
			}
			obj(m, "box")["elements"] = list
		}},
		{"text too long", elementBody, func(m map[string]any) { obj(m, "element")["text"] = long(MaxTextLength + 1) }},
		{"html too long", elementBody, func(m map[string]any) { obj(m, "element")["html"] = long(MaxHTMLLength + 1) }},
		{"non-ASCII text too long", elementBody, func(m map[string]any) {
			obj(m, "element")["text"] = strings.Repeat("é", MaxTextLength+1)
		}},
		{"client hints missing mobile", elementBody, func(m map[string]any) { delete(obj(m, "client_hints"), "mobile") }},
		{"upper-case top-level key", elementBody, func(m map[string]any) { m["KIND"] = "box" }},
		{"upper-case key replacing a field", elementBody, func(m map[string]any) {
			delete(m, "kind")
			m["Kind"] = "element"
		}},
		{"capitalized nested key", elementBody, func(m map[string]any) {
			r := obj(m, "element", "rect")
			delete(r, "width")
			r["Width"] = 10
		}},
		{"capitalized box element key", boxBody, func(m map[string]any) {
			el := m["box"].(map[string]any)["elements"].([]any)[0].(map[string]any)
			delete(el, "tag")
			el["TAG"] = "h2"
		}},
		{"element mark with null box", elementBody, func(m map[string]any) { m["box"] = nil }},
		{"box mark with null element", boxBody, func(m map[string]any) { m["element"] = nil }},
		{"null title", elementBody, func(m map[string]any) { m["title"] = nil }},
		{"null client hints", elementBody, func(m map[string]any) { m["client_hints"] = nil }},
		{"null rect field", elementBody, func(m map[string]any) { obj(m, "element", "rect")["x"] = nil }},
		{"object where scalar expected", elementBody, func(m map[string]any) { m["url"] = map[string]any{} }},
		{"list where object expected", elementBody, func(m map[string]any) { m["viewport"] = []any{} }},
		{"url with port but no host", elementBody, func(m map[string]any) { m["url"] = "http://:3000/path" }},
		{"https url with port but no host", elementBody, func(m map[string]any) { m["url"] = "https://:443/" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode(edit(t, tc.base, tc.fn)); err == nil {
				t.Error("Decode accepted an invalid body")
			}
		})
	}
}

func TestDecodeRejectsMalformedJSON(t *testing.T) {
	for _, body := range []string{"", "[]", "{", elementBody + "{}", elementBody + "}", `"x"`} {
		if _, err := Decode([]byte(body)); err == nil {
			t.Errorf("Decode accepted %q", body)
		}
	}
}

func TestDecodeRejectsDuplicateKeys(t *testing.T) {
	bodies := map[string]string{
		"top-level":   strings.Replace(elementBody, `"kind": "element",`, `"kind": "element", "kind": "box",`, 1),
		"nested":      strings.Replace(elementBody, `"x": 24,`, `"x": 24, "x": 25,`, 1),
		"case-only":   strings.Replace(elementBody, `"kind": "element",`, `"kind": "element", "Kind": "element",`, 1),
		"in box item": strings.Replace(boxBody, `"tag": "h2",`, `"tag": "h2", "tag": "h3",`, 1),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(body)); err == nil {
				t.Error("Decode accepted a body with a duplicate key")
			}
		})
	}
}

func TestDecodeUnknownKeyErrorNamesPath(t *testing.T) {
	_, err := Decode(edit(t, elementBody, func(m map[string]any) { obj(m, "element", "rect")["Width"] = 1 }))
	if err == nil || !strings.Contains(err.Error(), `"element.rect.Width"`) {
		t.Errorf("error should name element.rect.Width, got %v", err)
	}
}

func TestDecodeAcceptsHostWithPort(t *testing.T) {
	for _, u := range []string{"http://localhost:3000/", "http://[::1]:8080/x", "https://dev.example.ts.net"} {
		body := edit(t, elementBody, func(m map[string]any) { m["url"] = u })
		if _, err := Decode(body); err != nil {
			t.Errorf("%s rejected: %v", u, err)
		}
	}
}

func TestDecodeLimitsCountCodePoints(t *testing.T) {
	for _, s := range []string{"é", "€", "😀"} {
		t.Run(s, func(t *testing.T) {
			text := strings.Repeat(s, MaxTextLength)
			html := strings.Repeat(s, MaxHTMLLength)
			body := edit(t, elementBody, func(m map[string]any) {
				obj(m, "element")["text"] = text
				obj(m, "element")["html"] = html
			})
			m, err := Decode(body)
			if err != nil {
				t.Fatalf("text and html at the limit rejected: %v", err)
			}
			if m.Element.Text != text || m.Element.HTML != html {
				t.Error("text or html changed")
			}
		})
	}
}

func TestDecodeAcceptsLimits(t *testing.T) {
	body := edit(t, boxBody, func(m map[string]any) {
		el := m["box"].(map[string]any)["elements"].([]any)[0]
		list := make([]any, MaxBoxElements)
		for i := range list {
			list[i] = el
		}
		obj(m, "box")["elements"] = list
		obj(m, "box", "rect")["width"] = 0
		obj(m, "box", "rect")["x"] = -5
		obj(m, "viewport")["scroll_y"] = -10
	})
	if _, err := Decode(body); err != nil {
		t.Fatalf("valid limits rejected: %v", err)
	}
}

func TestDecodeErrorNamesField(t *testing.T) {
	_, err := Decode(edit(t, elementBody, func(m map[string]any) { delete(obj(m, "element", "rect"), "height") }))
	if err == nil || !strings.Contains(err.Error(), "element.rect") {
		t.Errorf("error should name element.rect, got %v", err)
	}
	_, err = Decode(edit(t, elementBody, func(m map[string]any) { m["extra"] = 1 }))
	if err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("error should name the unknown field, got %v", err)
	}
}

func ExampleDecode() {
	_, err := Decode([]byte(`{"kind": "element", "url": "http://localhost:3000/#top"}`))
	fmt.Println(err)
	// Output: "url" must not contain a fragment
}
