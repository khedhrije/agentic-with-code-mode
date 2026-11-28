import { useEffect, useRef, useState } from "react";
import { useConversations } from "../api/conversations";
import { errorMessage } from "../api/http";

interface ConversationListProps {
  selectedId: string | undefined;
  onSelect: (id: string) => void;
  onCreate: () => void;
  onDelete: (id: string) => void;
  creating: boolean;
  deletingId: string | null;
}

/** Panneau « Conversations » avec scroll infini. */
export function ConversationList({
  selectedId,
  onSelect,
  onCreate,
  onDelete,
  creating,
  deletingId,
}: ConversationListProps) {
  const [filter, setFilter] = useState("");
  const { data, fetchNextPage, hasNextPage, isFetchingNextPage, isLoading, isError, error } =
    useConversations();

  const conversations = data?.items ?? [];
  const total = data?.total ?? 0;
  const filtered = conversations.filter((c) =>
    c.title.toLowerCase().includes(filter.toLowerCase()),
  );

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const sentinelRef = useRef<HTMLDivElement | null>(null);

  // Charger plus quand le sentinel devient visible.
  useEffect(() => {
    const sentinel = sentinelRef.current;
    if (sentinel === null || !hasNextPage) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0].isIntersecting && !isFetchingNextPage) {
          void fetchNextPage();
        }
      },
      { rootMargin: "50px" },
    );
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [hasNextPage, isFetchingNextPage, fetchNextPage]);

  return (
    <aside className="cp-ctx" aria-label="Conversations">
      <div className="cp-ctx-head">
        <span className="cp-ctx-title">Conversations</span>
        <span className="cp-msg-status">{total > 0 ? `${total}` : ""}</span>
      </div>
      <div className="cp-ctx-action">
        <button
          type="button"
          className="cp-btn cp-btn-primary cp-btn-sm cp-btn-block"
          onClick={onCreate}
          disabled={creating}
        >
          {creating ? "Création…" : "Nouvelle conversation"}
        </button>
      </div>
      <div className="cp-ctx-search">
        <label className="cp-search">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden>
            <circle cx="11" cy="11" r="7" />
            <path d="m20 20-3.5-3.5" strokeLinecap="round" />
          </svg>
          <input
            className="cp-search-input"
            type="search"
            placeholder="Rechercher…"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
        </label>
      </div>
      <div className="cp-ctx-body" ref={scrollRef}>
        {isError && (
          <div className="cp-alert cp-alert-danger">
            <p>{errorMessage(error)}</p>
          </div>
        )}
        {isLoading && <p className="cp-msg-status">chargement…</p>}
        {!isLoading && filtered.length === 0 && !isError && (
          <p className="cp-msg-status">aucune conversation</p>
        )}
        {filtered.map((conversation) => {
          const selected = conversation.id === selectedId;
          return (
            <div
              key={conversation.id}
              style={{
                display: "flex",
                alignItems: "center",
                gap: "var(--space-2)",
                padding: "var(--space-2)",
                borderRadius: "var(--radius-md)",
                background: selected ? "var(--accent-soft)" : "transparent",
                color: selected ? "var(--accent)" : "var(--ink)",
                cursor: "pointer",
              }}
              onClick={() => onSelect(conversation.id)}
              role="button"
              tabIndex={0}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") onSelect(conversation.id);
              }}
            >
              <span
                style={{
                  minWidth: 0,
                  flex: 1,
                  fontSize: 14,
                  lineHeight: "20px",
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                  whiteSpace: "nowrap",
                }}
              >
                {conversation.title !== "" ? conversation.title : "Conversation"}
              </span>
              {deletingId === conversation.id ? (
                <span className="cp-spinner" aria-hidden />
              ) : (
                <button
                  type="button"
                  className="cp-btn cp-btn-ghost cp-btn-sm"
                  aria-label="Supprimer la conversation"
                  onClick={(e) => {
                    e.stopPropagation();
                    onDelete(conversation.id);
                  }}
                  style={{ height: 24, width: 24, padding: 0, flex: "none" }}
                >
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden>
                    <path d="M4 7h16M9 7V5a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2M6 7l1 13a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1l1-13" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                </button>
              )}
            </div>
          );
        })}

        {/* Sentinel pour le scroll infini des conversations */}
        <div ref={sentinelRef} style={{ height: 1 }} />
        {isFetchingNextPage && (
          <p className="cp-msg-status" style={{ textAlign: "center", padding: "var(--space-2)" }}>
            <span className="cp-spinner" aria-hidden /> chargement…
          </p>
        )}
      </div>
      <div className="cp-ctx-foot">
        <span className="cp-msg-status">
          {conversations.length}/{total} conversation{total > 1 ? "s" : ""}
        </span>
      </div>
    </aside>
  );
}
