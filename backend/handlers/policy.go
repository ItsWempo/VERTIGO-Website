package handlers

import (
	"bytes"
	"errors"
	"html/template"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

func PolicyPage(markdown []byte, relatedPath, relatedTitle string) (fiber.Handler, error) {
	firstLine, body, _ := bytes.Cut(markdown, []byte("\n"))
	heading, ok := strings.CutPrefix(string(firstLine), "# ")
	heading = strings.TrimSpace(heading)
	if !ok || heading == "" || len(bytes.TrimSpace(body)) == 0 {
		return nil, errors.New("expected a Markdown title and body")
	}

	var html bytes.Buffer
	renderer := goldmark.New(goldmark.WithExtensions(extension.Linkify))
	if err := renderer.Convert(body, &html); err != nil {
		return nil, err
	}

	content := template.HTML(html.String())
	return func(c fiber.Ctx) error {
		c.Vary("HX-Request")
		return Render(c, "pages/policy", fiber.Map{
			"Title":        heading + " - WEMPOTEXIA",
			"Heading":      heading,
			"Content":      content,
			"RelatedPath":  relatedPath,
			"RelatedTitle": relatedTitle,
			"Partial":      c.Get("HX-Request") == "true",
		})
	}, nil
}
