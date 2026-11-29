import { useCallback, useEffect, useRef, useState } from "react";
import type { DisplayMessage } from "../api/types";
import { useMessages } from "../api/conversations";
import type { LiveTurn } from "../hooks/useChatTurn";
import { MessageBubble } from "./MessageBubble";
import { StreamingAnswer } from "./StreamingAnswer";

interface MessageListProps {
  conversationId: string;
  localMessages: DisplayMessage[];
  live: LiveTurn | null;
}

/** Fil de messages : les derniers chargés d'abord, les plus anciens
 *  au bouton « messages plus anciens ». Auto-scroll en bas pendant le
 *  streaming. */
export function MessageList({ conversationId, localMessages, live }: MessageListProps) {
  const { data, isLoading, isError } = useMessages(conversationId);
  const [older, setOlder] = useState<DisplayMessage[]>([]);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [noMore, setNoMore] = useState(false);

  const rawHistory = (data?.messages as DisplayMessage[]) ?? [];
  // Ne montrer que les vraies conversations : les messages user et les
  // réponses assistant finales (avec du texte). Les messages tool et les
  // assistant vides (wrappers d'appels d'outils) sont masqués.
  const history = rawHistory.filter(
    (m: DisplayMessage) => m.role === "user" || (m.role === "assistant" && m.content && m.content.trim().length > 0),
  );
  const total = data?.total ?? 0;

  const containerRef = useRef<HTMLDivElement | null>(null);
  const stickRef = useRef(true);

  const allMessages = [...older, ...history, ...localMessages.filter((m) => {
    // Le message assistant local porte l'id réel renvoyé par le tour :
    // déduplication directe.
    if (history.some((h: DisplayMessage) => h.id === m.id)) return false;
    // Le message user local a un id client (local-user-…) : le
    // rapprocher de sa copie persistée par contenu + horodatage pour
    // éviter le doublon après le rafraîchissement de l'historique.
    if (m.role === "user") {
      const localTime = Date.parse(m.created_at);
      const persisted = history.some(
        (h: DisplayMessage) =>
          h.role === "user" &&
          h.content === m.content &&
          Date.parse(h.created_at) >= localTime - 2000,
      );
      if (persisted) return false;
    }
    return true;
  })];

  // Auto-scroll en bas si on y était déjà.
  useEffect(() => {
    const el = containerRef.current;
    if (el !== null && stickRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  });

  // Scroll initial vers le bas quand la conversation change.
  useEffect(() => {
    stickRef.current = true;
    setOlder([]);
    setNoMore(false);
    const el = containerRef.current;
    if (el !== null) {
      el.scrollTop = el.scrollHeight;
    }
  }, [conversationId]);

  const handleScroll = useCallback(() => {
    const el = containerRef.current;
    if (el === null) return;
    stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 90;
  }, []);

  // Charger les messages plus anciens.
  const loadOlder = useCallback(async () => {
    if (loadingOlder || noMore) return;
    setLoadingOlder(true);
    try {
      const offset = older.length + history.length;
      const remaining = total - offset;
      if (remaining <= 0) {
        setNoMore(true);
        return;
      }
      const limit = Math.min(50, remaining);
      const resp = await fetch(
        `/api/conversations/${conversationId}/messages?limit=${limit}&offset=${offset}`,
      );
      if (!resp.ok) return;
      const d = await resp.json();
      if (d.messages && d.messages.length > 0) {
        setOlder((prev) => [...prev, ...d.messages]);
      } else {
        setNoMore(true);
      }
    } finally {
      setLoadingOlder(false);
    }
  }, [conversationId, older.length, history.length, total, loadingOlder, noMore]);

  const remainingCount = total - allMessages.length + (live !== null ? 0 : 0);

  return (
    <div className="conv-scroll" ref={containerRef} onScroll={handleScroll}>
      <div className="conv-column">
        {remainingCount > 0 && (
          <button
            type="button"
            onClick={() => void loadOlder()}
            disabled={loadingOlder}
            className="cp-btn cp-btn-ghost cp-btn-sm"
            style={{ margin: "0 auto var(--space-2)", display: "flex" }}
          >
            {loadingOlder ? (
              <>
                <span className="cp-spinner" aria-hidden /> chargement…
              </>
            ) : (
              `↑ ${remainingCount} message${remainingCount > 1 ? "s" : ""} plus ancien${remainingCount > 1 ? "s" : ""}`
            )}
          </button>
        )}

        {isLoading && <p className="cp-msg-status">chargement…</p>}
        {isError && (
          <div className="cp-alert cp-alert-danger">
            <p>Erreur de chargement.</p>
          </div>
        )}

        {allMessages.map((message) => (
          <MessageBubble key={message.id} message={message} conversationId={conversationId} />
        ))}
        {live !== null && <StreamingAnswer live={live} />}

        {allMessages.length === 0 && live === null && !isLoading && (
          <div className="cp-empty">
            <div className="cp-empty-title">Poser une première question</div>
            <p className="cp-empty-text">Chaque réponse montre le travail de l'agent.</p>
          </div>
        )}
      </div>
    </div>
  );
}
