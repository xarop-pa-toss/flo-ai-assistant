import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { renderRichText } from "./markdown";

function html(text: string): string {
  return renderToStaticMarkup(renderRichText(text));
}

describe("renderRichText", () => {
  it("leaves plain prose unchanged inside a paragraph", () => {
    const markup = html("Olá Flo, tudo bem?");
    expect(markup).toContain("<p");
    expect(markup).toContain("Olá Flo, tudo bem?");
    expect(markup).not.toContain("<strong");
    expect(markup).not.toContain("<em");
    expect(markup).not.toContain("<code");
  });

  it("renders bold as strong", () => {
    const markup = html("Isto é **importante** para ti.");
    expect(markup).toContain("<strong");
    expect(markup).toContain("importante");
    expect(markup).not.toContain("**");
  });

  it("renders italic as em", () => {
    const markup = html("Talvez *amanhã* chova.");
    expect(markup).toContain("<em");
    expect(markup).toContain("amanhã");
    expect(markup).not.toContain("*");
  });

  it("renders inline code as code", () => {
    const markup = html("Corre `bun run test` antes.");
    expect(markup).toContain("<code");
    expect(markup).toContain("bun run test");
    expect(markup).not.toContain("`");
  });

  it("renders fenced code as pre/code and keeps whitespace", () => {
    const source = "```go\nfunc main() {\n\treturn\n}\n```";
    const markup = html(source);
    expect(markup).toContain("<pre");
    expect(markup).toContain("<code");
    expect(markup).toContain("func main() {\n\treturn\n}");
    expect(markup).not.toContain("```");
  });

  it("renders unordered lists as ul/li", () => {
    const markup = html("- leite\n- pão\n- café");
    expect(markup).toContain("<ul");
    expect(markup).toContain("<li>leite</li>");
    expect(markup).toContain("<li>pão</li>");
    expect(markup).toContain("<li>café</li>");
  });

  it("renders ordered lists as ol/li", () => {
    const markup = html("1. primeiro\n2. segundo\n3. terceiro");
    expect(markup).toContain("<ol");
    expect(markup).toContain("<li>primeiro</li>");
    expect(markup).toContain("<li>terceiro</li>");
  });

  it("renders headings as small semantic headings", () => {
    expect(html("# Título")).toContain("<h1");
    expect(html("## Secção")).toContain("<h2");
    expect(html("### Detalhe")).toContain("<h3");
  });

  it("keeps script markup inert as escaped text", () => {
    const markup = html('Olá <script>alert("x")</script>');
    expect(markup).toContain("&lt;script&gt;");
    expect(markup).not.toContain("<script");
  });

  it("leaves unclosed bold markers literal", () => {
    const markup = html("Ficou **por fechar aqui");
    expect(markup).toContain("**por fechar aqui");
    expect(markup).not.toContain("<strong");
  });

  it("turns single newlines inside a paragraph into spaces", () => {
    const markup = html("linha um\nlinha dois\nlinha três");
    expect(markup).toContain("linha um linha dois linha três");
  });

  it("separates blank-line paragraphs and mixes inline syntax", () => {
    const markup = html("Primeiro **parágrafo**.\n\nSegundo com `código`.");
    expect(markup.match(/<p/g)).toHaveLength(2);
    expect(markup).toContain("<strong");
    expect(markup).toContain("<code");
  });
});

describe("tables and JSON documents", () => {
  it("renders a pipe table as cells, not as pipes", () => {
    const markup = html(
      "| estação | canal |\n| --- | --- |\n| SomaFM | Groove Salad |"
    );
    expect(markup).toContain("<table");
    expect(markup).toContain("Groove Salad");
    expect(markup).not.toContain("|");
  });

  it("keeps a paragraph with a stray pipe as text", () => {
    const markup = html("a | b");
    expect(markup).not.toContain("<table");
    expect(markup).toContain("a | b");
  });

  it("renders a JSON reply as a readable tree", () => {
    const markup = html(
      JSON.stringify({
        stations: [{ id: "somafm-groovesalad", label: "Groove Salad" }],
        total: 1,
      })
    );
    expect(markup).toContain("<dl");
    expect(markup).toContain("Groove Salad");
    expect(markup).not.toContain("{&quot;");
  });

  it("still renders prose that only starts with a brace as text", () => {
    const markup = html("{not json} and more");
    expect(markup).not.toContain("<dl");
    expect(markup).toContain("{not json}");
  });
});
