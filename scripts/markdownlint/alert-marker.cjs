// GitHub renders an alert (`> [!NOTE]`, `> [!WARNING]`, ...) only when the
// marker stands alone on the first line of the blockquote. Text on the same
// line turns the alert into a plain quote. The fix moves the text to the next
// line of the blockquote.
//
// GitHub also renders an alert only at the top level of the document. Inside a
// list item or another blockquote it is a plain quote that starts with the
// literal marker. There is no fix: move the alert out of the list or quote.
// GitHub matches the marker name case-insensitively.
const marker = /^(\s*>\s*)\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]([ \t]+)\S/i;
const nestedMarker = /^>\s*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]/i;
const containers = new Set(["blockQuote", "listOrdered", "listUnordered"]);

module.exports = {
  names: ["github-alert-marker"],
  description: "GitHub alert marker must be alone on its line, at the top level",
  tags: ["blockquote", "github"],
  parser: "micromark",
  function: (params, onError) => {
    // Skip lines inside code blocks, which may show the syntax, and report
    // alerts nested in a list or blockquote.
    const code = new Set();
    const walk = (tokens, nested) => {
      for (const token of tokens) {
        if (token.type === "codeFenced" || token.type === "codeIndented") {
          for (let l = token.startLine; l <= token.endLine; l++) code.add(l);
        }
        if (nested && token.type === "blockQuote") {
          const line = params.lines[token.startLine - 1];
          const m = nestedMarker.exec(line.slice(token.startColumn - 1));
          if (m) {
            onError({
              lineNumber: token.startLine,
              detail:
                "Move the alert out of the list or blockquote; GitHub renders " +
                "a nested alert as a plain quote",
              context: m[0],
            });
          }
        }
        walk(token.children, nested || containers.has(token.type));
      }
    };
    walk(params.parsers.micromark.tokens, false);
    params.lines.forEach((line, i) => {
      const m = marker.exec(line);
      if (!m || code.has(i + 1)) return;
      const end = m[1].length + m[2].length + 3; // after "[!NAME]"
      onError({
        lineNumber: i + 1,
        detail: "Put the text of the alert on the next line",
        context: line.slice(0, end),
        fixInfo: {
          editColumn: end + 1,
          deleteCount: m[3].length,
          insertText: "\n" + m[1].replace(/\s+$/, " "),
        },
      });
    });
  },
};
