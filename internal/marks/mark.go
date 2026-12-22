// Package marks holds the mark types, validates new marks, and stores marks
// as plain JSON files. HTTP handlers and MCP tools both use this package, so
// there is one data path for reading, writing, and deleting marks.
package marks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"
)

// SchemaVersion is the version of the mark file format.
const SchemaVersion = 1

// Length limits, counted in Unicode code points.
const (
	MaxTextLength  = 200
	MaxHTMLLength  = 2000
	MaxBoxElements = 20
)

// Mark kinds.
const (
	KindElement = "element"
	KindBox     = "box"
)

// Mark is one saved mark, as stored in marks/M-<n>.json.
type Mark struct {
	SchemaVersion int          `json:"schema_version"`
	ID            string       `json:"id"`
	Number        int          `json:"number"`
	Kind          string       `json:"kind"`
	CreatedAt     string       `json:"created_at"`
	URL           string       `json:"url"`
	Title         string       `json:"title"`
	Element       *Element     `json:"element,omitempty"`
	Box           *Box         `json:"box,omitempty"`
	Viewport      Viewport     `json:"viewport"`
	Screen        Screen       `json:"screen"`
	UserAgent     string       `json:"user_agent"`
	ClientHints   *ClientHints `json:"client_hints,omitempty"`
}

// Rect is a rectangle in CSS pixels relative to the document origin.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Element describes the element selected by an element mark.
type Element struct {
	Selector      string `json:"selector"`
	Tag           string `json:"tag"`
	Text          string `json:"text"`
	HTML          string `json:"html"`
	HTMLTruncated bool   `json:"html_truncated"`
	Rect          Rect   `json:"rect"`
}

// Box describes the area drawn for a box mark and the elements inside it.
type Box struct {
	Rect              Rect         `json:"rect"`
	Elements          []BoxElement `json:"elements"`
	ElementsTruncated bool         `json:"elements_truncated"`
}

// BoxElement is one element found inside a box.
type BoxElement struct {
	Selector string `json:"selector"`
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	Rect     Rect   `json:"rect"`
}

// Viewport records the browser viewport and scroll position.
type Viewport struct {
	Width            float64 `json:"width"`
	Height           float64 `json:"height"`
	DevicePixelRatio float64 `json:"device_pixel_ratio"`
	ScrollX          float64 `json:"scroll_x"`
	ScrollY          float64 `json:"scroll_y"`
}

// Screen records the device screen size.
type Screen struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// ClientHints holds navigator.userAgentData values when the browser offers them.
type ClientHints struct {
	Platform string `json:"platform"`
	Mobile   bool   `json:"mobile"`
}

// The input types mirror the body the overlay sends. Pointers tell a missing
// field apart from a zero value, so required fields can be enforced.
type input struct {
	Kind        *string       `json:"kind"`
	URL         *string       `json:"url"`
	Title       *string       `json:"title"`
	Element     *inElement    `json:"element"`
	Box         *inBox        `json:"box"`
	Viewport    *inViewport   `json:"viewport"`
	Screen      *inScreen     `json:"screen"`
	UserAgent   *string       `json:"user_agent"`
	ClientHints *inClientHint `json:"client_hints"`
}

type inRect struct {
	X      *float64 `json:"x"`
	Y      *float64 `json:"y"`
	Width  *float64 `json:"width"`
	Height *float64 `json:"height"`
}

type inElement struct {
	Selector      *string `json:"selector"`
	Tag           *string `json:"tag"`
	Text          *string `json:"text"`
	HTML          *string `json:"html"`
	HTMLTruncated *bool   `json:"html_truncated"`
	Rect          *inRect `json:"rect"`
}

type inBox struct {
	Rect              *inRect        `json:"rect"`
	Elements          []inBoxElement `json:"elements"`
	ElementsTruncated *bool          `json:"elements_truncated"`
}

type inBoxElement struct {
	Selector *string `json:"selector"`
	Tag      *string `json:"tag"`
	Text     *string `json:"text"`
	Rect     *inRect `json:"rect"`
}

type inViewport struct {
	Width            *float64 `json:"width"`
	Height           *float64 `json:"height"`
	DevicePixelRatio *float64 `json:"device_pixel_ratio"`
	ScrollX          *float64 `json:"scroll_x"`
	ScrollY          *float64 `json:"scroll_y"`
}

type inScreen struct {
	Width  *float64 `json:"width"`
	Height *float64 `json:"height"`
}

type inClientHint struct {
	Platform *string `json:"platform"`
	Mobile   *bool   `json:"mobile"`
}

// shape describes the allowed structure of a JSON value. A nil shape is a
// scalar, a shape with fields is an object, and a shape with items is a list.
type shape struct {
	fields map[string]*shape
	items  *shape
}

func object(fields map[string]*shape) *shape { return &shape{fields: fields} }

var (
	rectShape = object(map[string]*shape{"x": nil, "y": nil, "width": nil, "height": nil})

	inputShape = object(map[string]*shape{
		"kind":  nil,
		"url":   nil,
		"title": nil,
		"element": object(map[string]*shape{
			"selector": nil, "tag": nil, "text": nil, "html": nil, "html_truncated": nil, "rect": rectShape,
		}),
		"box": object(map[string]*shape{
			"rect": rectShape,
			"elements": {items: object(map[string]*shape{
				"selector": nil, "tag": nil, "text": nil, "rect": rectShape,
			})},
			"elements_truncated": nil,
		}),
		"viewport": object(map[string]*shape{
			"width": nil, "height": nil, "device_pixel_ratio": nil, "scroll_x": nil, "scroll_y": nil,
		}),
		"screen":       object(map[string]*shape{"width": nil, "height": nil}),
		"user_agent":   nil,
		"client_hints": object(map[string]*shape{"platform": nil, "mobile": nil}),
	})
)

// Decode parses and validates the JSON body of a new mark. Unknown fields
// anywhere are rejected, including the server-set fields schema_version, id,
// number, and created_at. The returned mark has those fields unset; Create
// sets them.
func Decode(data []byte) (*Mark, error) {
	// encoding/json matches keys case-insensitively, keeps the last of
	// duplicate keys, and treats null like an absent field, so the exact
	// structure is checked first. After this a nil pointer in input means the
	// field was absent.
	if err := checkShape(json.NewDecoder(bytes.NewReader(data)), inputShape, ""); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var in input
	if err := dec.Decode(&in); err != nil {
		return nil, fmt.Errorf("invalid JSON: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON object")
	}
	return in.mark()
}

// checkShape reads one JSON value from dec and checks that it has shape s:
// field names match exactly, no field appears twice, no value is null, and
// objects and lists appear only where s has them. Scalar types are checked
// later by the typed decode.
func checkShape(dec *json.Decoder, s *shape, path string) error {
	name := path
	if name == "" {
		name = "body"
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid JSON: %v", err)
	}
	switch tok {
	case nil:
		return fmt.Errorf("%q must not be null", name)
	case json.Delim('{'):
		if s == nil || s.fields == nil {
			return fmt.Errorf("%q must not be an object", name)
		}
		seen := map[string]bool{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid JSON: %v", err)
			}
			key := keyTok.(string)
			field := key
			if path != "" {
				field = path + "." + key
			}
			sub, ok := s.fields[key]
			if !ok {
				return fmt.Errorf("unknown field %q", field)
			}
			if seen[key] {
				return fmt.Errorf("duplicate field %q", field)
			}
			seen[key] = true
			if err := checkShape(dec, sub, field); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("invalid JSON: %v", err)
		}
	case json.Delim('['):
		if s == nil || s.items == nil {
			return fmt.Errorf("%q must not be a list", name)
		}
		for i := 0; dec.More(); i++ {
			if err := checkShape(dec, s.items, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("invalid JSON: %v", err)
		}
	default:
		if s != nil {
			return fmt.Errorf("%q has the wrong type", name)
		}
	}
	return nil
}

func (in *input) mark() (*Mark, error) {
	kind, err := str(in.Kind, "kind")
	if err != nil {
		return nil, err
	}
	rawURL, err := str(in.URL, "url")
	if err != nil {
		return nil, err
	}
	if err := checkURL(rawURL); err != nil {
		return nil, err
	}
	ua, err := str(in.UserAgent, "user_agent")
	if err != nil {
		return nil, err
	}
	m := &Mark{Kind: kind, URL: rawURL, UserAgent: ua}
	if in.Title != nil {
		m.Title = *in.Title
	}

	switch kind {
	case KindElement:
		if in.Box != nil {
			return nil, errors.New(`"box" is not allowed in an element mark`)
		}
		if m.Element, err = in.Element.element(); err != nil {
			return nil, err
		}
	case KindBox:
		if in.Element != nil {
			return nil, errors.New(`"element" is not allowed in a box mark`)
		}
		if m.Box, err = in.Box.box(); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf(`"kind" must be %q or %q`, KindElement, KindBox)
	}

	if m.Viewport, err = in.Viewport.viewport(); err != nil {
		return nil, err
	}
	if m.Screen, err = in.Screen.screen(); err != nil {
		return nil, err
	}
	if in.ClientHints != nil {
		ch := in.ClientHints
		if ch.Platform == nil || ch.Mobile == nil {
			return nil, errors.New(`"client_hints" needs "platform" and "mobile"`)
		}
		m.ClientHints = &ClientHints{Platform: *ch.Platform, Mobile: *ch.Mobile}
	}
	return m, nil
}

func (e *inElement) element() (*Element, error) {
	if e == nil {
		return nil, errors.New(`"element" is required in an element mark`)
	}
	sel, tag, text, err := describe(e.Selector, e.Tag, e.Text, "element")
	if err != nil {
		return nil, err
	}
	html, err := str(e.HTML, "element.html")
	if err != nil {
		return nil, err
	}
	if utf8.RuneCountInString(html) > MaxHTMLLength {
		return nil, fmt.Errorf(`"element.html" is longer than %d characters`, MaxHTMLLength)
	}
	if e.HTMLTruncated == nil {
		return nil, errors.New(`"element.html_truncated" is required`)
	}
	r, err := e.Rect.rect("element.rect")
	if err != nil {
		return nil, err
	}
	return &Element{Selector: sel, Tag: tag, Text: text, HTML: html, HTMLTruncated: *e.HTMLTruncated, Rect: r}, nil
}

func (b *inBox) box() (*Box, error) {
	if b == nil {
		return nil, errors.New(`"box" is required in a box mark`)
	}
	r, err := b.Rect.rect("box.rect")
	if err != nil {
		return nil, err
	}
	if b.Elements == nil {
		return nil, errors.New(`"box.elements" is required (it may be an empty list)`)
	}
	if len(b.Elements) > MaxBoxElements {
		return nil, fmt.Errorf(`"box.elements" has more than %d items`, MaxBoxElements)
	}
	if b.ElementsTruncated == nil {
		return nil, errors.New(`"box.elements_truncated" is required`)
	}
	box := &Box{Rect: r, Elements: make([]BoxElement, 0, len(b.Elements)), ElementsTruncated: *b.ElementsTruncated}
	for i, e := range b.Elements {
		name := fmt.Sprintf("box.elements[%d]", i)
		sel, tag, text, err := describe(e.Selector, e.Tag, e.Text, name)
		if err != nil {
			return nil, err
		}
		er, err := e.Rect.rect(name + ".rect")
		if err != nil {
			return nil, err
		}
		box.Elements = append(box.Elements, BoxElement{Selector: sel, Tag: tag, Text: text, Rect: er})
	}
	return box, nil
}

// describe checks the selector, tag, and text shared by elements and box elements.
func describe(selector, tag, text *string, name string) (string, string, string, error) {
	sel, err := nonEmpty(selector, name+".selector")
	if err != nil {
		return "", "", "", err
	}
	t, err := nonEmpty(tag, name+".tag")
	if err != nil {
		return "", "", "", err
	}
	txt, err := str(text, name+".text")
	if err != nil {
		return "", "", "", err
	}
	if utf8.RuneCountInString(txt) > MaxTextLength {
		return "", "", "", fmt.Errorf(`"%s.text" is longer than %d characters`, name, MaxTextLength)
	}
	return sel, t, txt, nil
}

func (r *inRect) rect(name string) (Rect, error) {
	if r == nil {
		return Rect{}, fmt.Errorf("%q is required", name)
	}
	if r.X == nil || r.Y == nil || r.Width == nil || r.Height == nil {
		return Rect{}, fmt.Errorf(`%q needs numeric "x", "y", "width", and "height"`, name)
	}
	if *r.Width < 0 || *r.Height < 0 {
		return Rect{}, fmt.Errorf(`%q: "width" and "height" must be zero or more`, name)
	}
	return Rect{X: *r.X, Y: *r.Y, Width: *r.Width, Height: *r.Height}, nil
}

func (v *inViewport) viewport() (Viewport, error) {
	if v == nil {
		return Viewport{}, errors.New(`"viewport" is required`)
	}
	if v.Width == nil || v.Height == nil || v.DevicePixelRatio == nil || v.ScrollX == nil || v.ScrollY == nil {
		return Viewport{}, errors.New(`"viewport" needs numeric "width", "height", "device_pixel_ratio", "scroll_x", and "scroll_y"`)
	}
	if *v.Width <= 0 || *v.Height <= 0 || *v.DevicePixelRatio <= 0 {
		return Viewport{}, errors.New(`"viewport": "width", "height", and "device_pixel_ratio" must be greater than zero`)
	}
	return Viewport{Width: *v.Width, Height: *v.Height, DevicePixelRatio: *v.DevicePixelRatio, ScrollX: *v.ScrollX, ScrollY: *v.ScrollY}, nil
}

func (s *inScreen) screen() (Screen, error) {
	if s == nil {
		return Screen{}, errors.New(`"screen" is required`)
	}
	if s.Width == nil || s.Height == nil {
		return Screen{}, errors.New(`"screen" needs numeric "width" and "height"`)
	}
	if *s.Width <= 0 || *s.Height <= 0 {
		return Screen{}, errors.New(`"screen": "width" and "height" must be greater than zero`)
	}
	return Screen{Width: *s.Width, Height: *s.Height}, nil
}

func str(s *string, name string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("%q is required", name)
	}
	return *s, nil
}

func nonEmpty(s *string, name string) (string, error) {
	if s == nil || *s == "" {
		return "", fmt.Errorf("%q is required and must not be empty", name)
	}
	return *s, nil
}

// checkURL accepts only absolute http or https URLs without a fragment, since
// fragments never identify a page for marks.
func checkURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf(`"url" must be an absolute http or https URL, got %q`, s)
	}
	if strings.Contains(s, "#") {
		return errors.New(`"url" must not contain a fragment`)
	}
	return nil
}
