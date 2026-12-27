package main

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Markdown converts user markdown to sanitized HTML safe for template.HTML.
type Markdown struct {
	md     goldmark.Markdown
	policy *bluemonday.Policy
}

func newMarkdown() *Markdown {
	p := bluemonday.UGCPolicy()
	// Only web and mail links; data: and every other scheme stay blocked.
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireNoFollowOnLinks(false)
	p.RequireNoReferrerOnLinks(false)
	return &Markdown{
		md:     goldmark.New(goldmark.WithExtensions(extension.Linkify)),
		policy: p,
	}
}

func (m *Markdown) Render(src string) template.HTML {
	var buf bytes.Buffer
	if err := m.md.Convert([]byte(src), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(src))
	}
	clean := m.policy.SanitizeBytes(buf.Bytes())
	return template.HTML(hardenLinks(clean))
}

// hardenLinks adds rel="noopener noreferrer" target="_blank" to external
// http(s) anchors and replaces any rel/target left behind by the sanitizer.
func hardenLinks(in []byte) string {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(bytes.NewReader(in), ctx)
	if err != nil {
		return string(in)
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			href := ""
			for _, a := range n.Attr {
				if a.Key == "href" {
					href = a.Val
				}
			}
			if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") {
				attrs := n.Attr[:0]
				for _, a := range n.Attr {
					if a.Key == "rel" || a.Key == "target" {
						continue
					}
					attrs = append(attrs, a)
				}
				n.Attr = append(attrs,
					html.Attribute{Key: "rel", Val: "noopener noreferrer"},
					html.Attribute{Key: "target", Val: "_blank"},
				)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	var out bytes.Buffer
	for _, n := range nodes {
		walk(n)
		if err := html.Render(&out, n); err != nil {
			return string(in)
		}
	}
	return out.String()
}
