import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import rehypeHighlight from "rehype-highlight";
import hljs from "highlight.js/lib/common";

/** Rendu Markdown d'une réponse : corps de lecture, code coloré. */
export function MarkdownContent({ text }: { text: string }) {
  return (
    <div className="md-body">
      <ReactMarkdown remarkPlugins={[remarkGfm]} rehypePlugins={[rehypeHighlight]}>
        {text}
      </ReactMarkdown>
    </div>
  );
}

/** Bloc de code Corpus : en-tête (libellé + copie) et corps mono coloré. */
export function CodeBlock({ code, label }: { code: string; label?: string }) {
  const language = label ?? "javascript";
  let html = code;
  try {
    if (hljs.getLanguage(language)) {
      html = hljs.highlight(code, { language }).value;
    } else {
      html = hljs.highlightAuto(code).value;
    }
  } catch {
    /* coloration optionnelle */
  }
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code);
    } catch {
      /* presse-papiers indisponible */
    }
  };
  return (
    <div className="cp-code">
      <div className="cp-code-head">
        <span className="cp-code-lang">{language}</span>
        <button type="button" className="cp-code-copy" onClick={copy}>
          <CopyIcon />
          copier
        </button>
      </div>
      <pre>
        <code className="hljs" dangerouslySetInnerHTML={{ __html: html }} />
      </pre>
    </div>
  );
}

function CopyIcon() {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden>
      <rect x="9" y="9" width="11" height="11" rx="2" />
      <path d="M5 15V5a2 2 0 0 1 2-2h10" strokeLinecap="round" />
    </svg>
  );
}
