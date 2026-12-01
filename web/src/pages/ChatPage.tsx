import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router-dom";
import {
  useConversations,
  useCreateConversation,
  useDeleteConversation,
} from "../api/conversations";
import { useLLMModels, type LLMModel } from "../api/admin";
import { useConversationCost } from "../api/conversations";
import { ModelSelect } from "../components/ModelSelect";
import type { DisplayMessage } from "../api/types";
import { ApprovalModal } from "../components/ApprovalModal";
import { ConversationList } from "../components/ConversationList";
import { MessageList } from "../components/MessageList";
import { useChatTurn } from "../hooks/useChatTurn";

export function ChatPage() {
  const queryClient = useQueryClient();
  const params = useParams();
  const conversationId = params.conversationId;
  const costQuery = useConversationCost(conversationId);
  const conversationCost = costQuery.data ?? 0;
  const navigate = useNavigate();

  const conversationsQuery = useConversations();
  const conversations = conversationsQuery.data?.items ?? [];
  const createMutation = useCreateConversation();
  const deleteMutation = useDeleteConversation();

  const [localMessages, setLocalMessages] = useState<DisplayMessage[]>([]);
  const conversationIdRef = useRef<string | undefined>(conversationId);
  conversationIdRef.current = conversationId;

  const turn = useChatTurn();

  // Changement de conversation : on vide le fil local et on coupe le tour en cours.
  useEffect(() => {
    setLocalMessages([]);
    turn.cancel();
  }, [conversationId, turn.cancel]);

  const handleCreate = useCallback(() => {
    createMutation.mutate(undefined, {
      onSuccess: (conversation) => {
        navigate(`/chat/${conversation.id}`);
      },
    });
  }, [createMutation, navigate]);

  const handleDelete = useCallback(
    (id: string) => {
      deleteMutation.mutate(id, {
        onSuccess: () => {
          if (conversationIdRef.current === id) navigate("/chat");
        },
      });
    },
    [deleteMutation, navigate],
  );

  const handleSend = useCallback(
    async (content: string, modelId?: string) => {
      const id = conversationId;
      if (id === undefined || turn.busy) return;

      setLocalMessages((previous) => [
        ...previous,
        {
          id: `local-user-${crypto.randomUUID()}`,
          role: "user",
          content,
          created_at: new Date().toISOString(),
        },
      ]);

      const result = await turn.send(id, content, modelId);
      if (result === null) return;
      void queryClient.invalidateQueries({ queryKey: ["conversations"] });

      setLocalMessages((previous) => {
        if (conversationIdRef.current !== id) return previous;
        return [
          ...previous,
          {
            id: result.messageId,
            role: "assistant",
            content: result.content,
            created_at: new Date().toISOString(),
            trace: result.trace,
            aborted: result.outcome === "aborted" || undefined,
            errorMessage: result.trace.error ?? undefined,
          },
        ];
      });
    },
    [conversationId, turn],
  );

  const displayed = useMemo(() => localMessages, [localMessages]);

  const current = conversations.find((c) => c.id === conversationId);


  return (
    <div className="page-fill" style={{ flexDirection: "row" }}>
      <ConversationList
        selectedId={conversationId}
        creating={createMutation.isPending}
        deletingId={deleteMutation.isPending ? deleteMutation.variables ?? null : null}
        onSelect={(id) => navigate(`/chat/${id}`)}
        onCreate={handleCreate}
        onDelete={handleDelete}
      />

      <main className="cp-shell-main page-fill">
        {conversationId === undefined ? (
          <div className="cp-shell-content">
            <div className="cp-page">
              <div className="cp-empty">
                <div className="cp-empty-icon" aria-hidden>
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
                    <path d="M12 5v14M5 12h14" strokeLinecap="round" />
                  </svg>
                </div>
                <div className="cp-empty-title">Sélectionner une conversation</div>
                <p className="cp-empty-text">
                  Créez une conversation pour interroger les outils métier. Chaque réponse montre
                  le programme exécuté, les appels effectués et le volume échangé.
                </p>
                <div style={{ marginTop: "var(--space-4)" }}>
                  <button
                    type="button"
                    className="cp-btn cp-btn-primary"
                    onClick={handleCreate}
                    disabled={createMutation.isPending}
                  >
                    {createMutation.isPending ? "Création…" : "Créer une conversation"}
                  </button>
                </div>
              </div>
            </div>
          </div>
        ) : (
          <div className="cp-shell-content page-fill">
            <header
              style={{
                display: "flex",
                alignItems: "center",
                gap: "var(--space-2)",
                padding: "var(--space-3) var(--space-4)",
                borderBottom: "1px solid var(--line)",
                flex: "none",
              }}
            >
              <span
                style={{
                  fontSize: 15,
                  fontWeight: 600,
                  minWidth: 0,
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                  whiteSpace: "nowrap",
                }}
              >
                {current?.title?.trim() !== "" && current?.title !== undefined
                  ? current.title
                  : "Conversation"}
              </span>
              {current !== undefined && current.model !== "" && (
                <span className="cp-badge" title="Modèle du dernier tour">
                  {current.model}
                </span>
              )}
              {conversationCost > 0 && (
                <span
                  className="cp-badge"
                  title="Coût LLM cumulé de la conversation"
                  style={{ fontVariantNumeric: "tabular-nums" }}
                >
                  ${conversationCost < 0.01 ? conversationCost.toFixed(5) : conversationCost.toFixed(2)}
                </span>
              )}
              {turn.demoActive && (
                <span className="cp-badge cp-badge-warning" title="Flux non livré — tour rejoué localement.">
                  mode démo
                </span>
              )}
              <span style={{ marginLeft: "auto" }} className="cp-msg-status">
                {displayed.length} message{displayed.length > 1 ? "s" : ""}
              </span>
            </header>


            <MessageList conversationId={conversationId} localMessages={displayed} live={turn.live} />

            <div className="conv-bottom">
              <Composer busy={turn.busy} onSend={handleSend} onStop={turn.cancel} />
            </div>
          </div>
        )}
      </main>

      {turn.approval !== null && (
        <ApprovalModal approval={turn.approval} onDecide={turn.decideApproval} onCancel={turn.cancel} />
      )}
    </div>
  );
}

function Composer({
  busy,
  onSend,
  onStop,
}: {
  busy: boolean;
  onSend: (content: string, modelId?: string) => void;
  onStop: () => void;
}) {
  const [value, setValue] = useState("");
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const { data: modelsData } = useLLMModels();
  const models = modelsData?.models ?? [];
  const activeModel = modelsData?.active_model ?? null;

  // Sélection du modèle : mémorisée globalement, persiste entre
  // conversations. Repli : modèle par défaut de l'administration.
  const [modelId, setModelId] = useState<string>(() => {
    try {
      return localStorage.getItem("codemode.model") ?? "";
    } catch {
      return "";
    }
  });
  const selectedModelId =
    modelId !== "" && models.some((m: LLMModel) => m.id === modelId) ? modelId : activeModel ?? "";
  const selectModel = (id: string) => {
    setModelId(id);
    try {
      localStorage.setItem("codemode.model", id);
    } catch { /* stockage indisponible */ }
  };

  useEffect(() => {
    const element = textareaRef.current;
    if (element === null) return;
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, 180)}px`;
  }, [value]);

  const submit = () => {
    const content = value.trim();
    if (content === "" || busy) return;
    setValue("");
    onSend(content, selectedModelId !== "" ? selectedModelId : undefined);
  };

  return (
    <div className="cp-composer">
      <textarea
          ref={textareaRef}
          rows={1}
          value={value}
          disabled={busy}
          placeholder={
            busy
              ? "un tour est en cours…"
              : "Poser une question… (Entrée : envoyer, Maj+Entrée : nouvelle ligne)"
          }
          onChange={(event) => setValue(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
            event.preventDefault();
            submit();
          }
        }}
      />
      <div className="cp-composer-bar">
        <ModelSelect
          models={models}
          activeModel={activeModel}
          value={selectedModelId}
          onChange={selectModel}
          disabled={busy}
        />
        <span className="cp-msg-status">
          conversation → programme → bac à sable → réponse
        </span>
        {busy ? (
          <button type="button" className="cp-btn cp-btn-danger cp-btn-sm" onClick={onStop}>
            Interrompre
          </button>
        ) : (
          <button
            type="button"
            className="cp-btn cp-btn-primary cp-btn-sm"
            onClick={submit}
            disabled={value.trim() === ""}
          >
            Envoyer
          </button>
        )}
      </div>
    </div>
  );
}

