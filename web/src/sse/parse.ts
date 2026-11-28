// Parseur SSE : lit un ReadableStream et produit des messages {event, data}.
// Format géré : blocs séparés par une ligne vide, champs `event:` et `data:`
// (plusieurs lignes data concaténées), fins de ligne CRLF ou LF.

export interface SseMessage {
  readonly event: string;
  readonly data: string;
}

function abortError(): Error {
  return new DOMException("flux interrompu", "AbortError");
}

export async function* readSse(
  body: ReadableStream<Uint8Array>,
  signal: AbortSignal,
): AsyncGenerator<SseMessage, void, void> {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";

  try {
    while (true) {
      if (signal.aborted) throw abortError();
      const { done, value } = await reader.read();
      if (done) break;

      buffer += decoder.decode(value, { stream: true }).replace(/\r\n?/g, "\n");

      let separator = buffer.indexOf("\n\n");
      while (separator !== -1) {
        const block = buffer.slice(0, separator);
        buffer = buffer.slice(separator + 2);
        const message = parseBlock(block);
        if (message !== null) yield message;
        separator = buffer.indexOf("\n\n");
      }
    }

    // Vide le décodeur puis le dernier bloc s'il n'était pas terminé par une ligne vide.
    buffer += decoder.decode();
    if (buffer.trim() !== "") {
      const message = parseBlock(buffer);
      if (message !== null) yield message;
    }
  } finally {
    reader.releaseLock();
  }
}

function parseBlock(block: string): SseMessage | null {
  let event = "message";
  const dataLines: string[] = [];

  for (const rawLine of block.split("\n")) {
    if (rawLine === "" || rawLine.startsWith(":")) continue;
    const colon = rawLine.indexOf(":");
    const field = colon === -1 ? rawLine : rawLine.slice(0, colon);
    let value = colon === -1 ? "" : rawLine.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "event") {
      event = value;
    } else if (field === "data") {
      dataLines.push(value);
    }
    // id:, retry: et commentaires sont ignorés.
  }

  if (dataLines.length === 0) return null;
  return { event, data: dataLines.join("\n") };
}
