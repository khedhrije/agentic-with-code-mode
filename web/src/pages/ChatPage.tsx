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
import { useVoiceSettings } from "../api/voice";
import { synthesizeSpeech, transcribeAudio } from "../api/voice";
import { ModelSelect } from "../components/ModelSelect";
import type { DisplayMessage } from "../api/types";
import { ApprovalModal } from "../components/ApprovalModal";
import { ConversationList } from "../components/ConversationList";
import { MessageList } from "../components/MessageList";
import { useChatTurn } from "../hooks/useChatTurn";

export function ChatPage() {
  const queryClient = useQueryClient();
  const [autoRead, setAutoRead] = useState<boolean>(() => {
    try {
      return localStorage.getItem("codemode.autoread") === "1";
    } catch {
      return false;
    }
  });
  const [voiceMode, setVoiceMode] = useState<boolean>(() => {
    try {
      return localStorage.getItem("codemode.mode") === "voice";
    } catch {
      return false;
    }
  });
  const voiceSettings = useVoiceSettings();
  const voiceEnabled = voiceSettings.data?.enabled ?? true;
  const setVoiceModePersisted = (v: boolean) => {
    setVoiceMode(v);
    try {
      localStorage.setItem("codemode.mode", v ? "voice" : "text");
    } catch { /* stockage indisponible */ }
  };
  const setAutoReadPersisted = (v: boolean) => {
    setAutoRead(v);
    try {
      localStorage.setItem("codemode.autoread", v ? "1" : "0");
    } catch { /* stockage indisponible */ }
  };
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

  // Mode vocal coupé depuis l'admin : revenir au mode texte.
  useEffect(() => {
    if (!voiceEnabled) setVoiceMode(false);
  }, [voiceEnabled]);

  // Lecteur partagé pour la lecture automatique : une seule voix à la
  // fois, l'URL est révoquée à chaque nouvelle lecture.
  const autoAudioRef = useRef<HTMLAudioElement | null>(null);
  const autoUrlRef = useRef<string | null>(null);
  const speakAuto = useCallback(async (text: string) => {
    try {
      autoAudioRef.current?.pause();
      if (autoUrlRef.current !== null) {
        URL.revokeObjectURL(autoUrlRef.current);
        autoUrlRef.current = null;
      }
      const url = await synthesizeSpeech(text);
      autoUrlRef.current = url;
      const audio = new Audio(url);
      autoAudioRef.current = audio;
      await audio.play();
    } catch { /* lecture silencieuse en cas d'échec */ }
  }, []);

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
      if (voiceEnabled && (autoRead || voiceMode) && result.content.trim() !== "") {
        speakAuto(result.content);
      }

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
    [conversationId, turn, autoRead, voiceMode, voiceEnabled, speakAuto],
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
              <Composer busy={turn.busy} onSend={handleSend} onStop={turn.cancel} autoRead={autoRead} setAutoRead={setAutoReadPersisted} voiceMode={voiceMode} setVoiceMode={setVoiceModePersisted} conversationId={conversationId} />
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
  autoRead,
  setAutoRead,
  voiceMode,
  setVoiceMode,
  conversationId,
}: {
  busy: boolean;
  onSend: (content: string, modelId?: string) => void;
  onStop: () => void;
  autoRead: boolean;
  setAutoRead: (v: boolean) => void;
  voiceMode: boolean;
  setVoiceMode: (v: boolean) => void;
  conversationId: string | undefined;
}) {
  const [value, setValue] = useState("");
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const { data: modelsData } = useLLMModels();
  const { data: voiceSettings } = useVoiceSettings();
  const voiceEnabled = voiceSettings?.enabled ?? true;
  const models = modelsData?.models ?? [];
  const activeModel = modelsData?.active_model ?? null;
  // En mode vocal : la dictée remplace la saisie et envoie directement.
  const dictation = useDictation((text) => {
    if (voiceMode) {
      onSend(text, selectedModelId !== "" ? selectedModelId : undefined);
    } else {
      setValue((v) => (v === "" ? text : v + " " + text));
    }
  }, conversationId);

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
      {voiceMode && voiceEnabled ? (
        <VoicePanel
          dictation={dictation}
          busy={busy}
          onStop={onStop}
        />
      ) : (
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
      )}
      <div className="cp-composer-bar">
        {voiceEnabled && <ModeToggle voiceMode={voiceMode} onChange={setVoiceMode} />}
        {voiceEnabled && !voiceMode && (
          <DictationButton dictation={dictation} busy={busy} />
        )}
        {voiceEnabled && !voiceMode && (
          <AutoReadToggle enabled={autoRead} onToggle={setAutoRead} />
        )}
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

/* ── Dictée (ASR), lecture automatique (TTS), modes ──────────────── */

export interface DictationState {
  state: "idle" | "recording" | "transcribing";
  error: string | null;
  toggle: () => void;
}

/** Enregistrement + transcription (MediaRecorder converti en WAV 16
 *  bits mono). Le texte reconnu va au callback ; les erreurs restent
 *  locales à l'état. */
function useDictation(
  onTranscribed: (text: string) => void,
  conversationId?: string,
): DictationState {
  const [state, setState] = useState<"idle" | "recording" | "transcribing">("idle");
  const [error, setError] = useState<string | null>(null);
  const recorderRef = useRef<MediaRecorder | null>(null);
  const chunksRef = useRef<Blob[]>([]);
  const streamRef = useRef<MediaStream | null>(null);
  const callbackRef = useRef(onTranscribed);
  callbackRef.current = onTranscribed;

  const cleanup = () => {
    if (recorderRef.current !== null && recorderRef.current.state !== "inactive") {
      recorderRef.current.stop();
    }
    recorderRef.current = null;
    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = null;
    chunksRef.current = [];
  };

  useEffect(() => cleanup, []);

  const start = async () => {
    setError(null);
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      streamRef.current = stream;
      const recorder = new MediaRecorder(stream);
      recorderRef.current = recorder;
      chunksRef.current = [];
      recorder.ondataavailable = (e) => {
        if (e.data.size > 0) chunksRef.current.push(e.data);
      };
      recorder.onstop = async () => {
        streamRef.current?.getTracks().forEach((track) => track.stop());
        streamRef.current = null;
        const recorded = new Blob(chunksRef.current, { type: recorder.mimeType });
        chunksRef.current = [];
        setState("transcribing");
        try {
          const result = await transcribeAudio(recorded, conversationId);
          if (result.text.trim() !== "") callbackRef.current(result.text.trim());
        } catch (e) {
          setError(e instanceof Error ? e.message : "transcription échouée");
        } finally {
          setState("idle");
        }
      };
      recorder.start();
      setState("recording");
    } catch {
      setError("micro indisponible");
      setState("idle");
    }
  };

  const toggle = () => {
    if (state === "recording") {
      recorderRef.current?.stop();
      return;
    }
    if (state === "idle") void start();
  };

  return { state, error, toggle };
}

/** Bouton micro compact (mode texte) : la dictée remplit le champ. */
function DictationButton({ dictation, busy }: { dictation: DictationState; busy: boolean }) {
  return (
    <>
      <button
        type="button"
        className={`cp-btn cp-btn-ghost cp-btn-sm${dictation.state === "recording" ? " is-danger" : ""}`}
        style={{ width: 28, height: 24, padding: 0, flex: "none" }}
        onClick={dictation.toggle}
        disabled={busy && dictation.state === "idle"}
        aria-label={dictation.state === "recording" ? "Arrêter la dictée" : "Dicter au micro"}
        title={
          dictation.error !== null
            ? dictation.error
            : dictation.state === "recording"
              ? "Arrêter la dictée"
              : dictation.state === "transcribing"
                ? "transcription…"
                : "Dicter au micro"
        }
      >
        {dictation.state === "transcribing" ? (
          <span className="cp-spinner" aria-hidden style={{ width: 12, height: 12 }} />
        ) : dictation.state === "recording" ? (
          <svg viewBox="0 0 24 24" width="14" height="14" fill="currentColor" aria-hidden style={{ color: "var(--danger)" }}>
            <rect x="9" y="6" width="6" height="12" rx="3" />
          </svg>
        ) : (
          <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
            <rect x="9" y="3" width="6" height="11" rx="3" />
            <path d="M5 11a7 7 0 0 0 14 0M12 18v3" strokeLinecap="round" />
          </svg>
        )}
      </button>
      {dictation.error !== null && (
        <span className="cp-msg-status is-danger" role="alert" style={{ fontSize: 11 }}>
          {dictation.error}
        </span>
      )}
    </>
  );
}

/** Bascule mode texte / mode vocal. */
function ModeToggle({ voiceMode, onChange }: { voiceMode: boolean; onChange: (v: boolean) => void }) {
  const base = "cp-btn cp-btn-sm";
  return (
    <div
      role="group"
      aria-label="Mode de saisie"
      style={{ display: "inline-flex", padding: 2, gap: 2, border: "1px solid var(--line)", borderRadius: "var(--radius-md)" }}
    >
      <button
        type="button"
        className={`${base}${voiceMode ? " cp-btn-ghost" : " cp-btn-primary"}`}
        style={{ padding: "2px 8px" }}
        onClick={() => onChange(false)}
        aria-pressed={!voiceMode}
        title="Mode texte : saisie au clavier"
      >
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
          <rect x="3" y="6" width="18" height="12" rx="2" />
          <path d="M7 10h.01M11 10h.01M15 10h.01M7 14h10" strokeLinecap="round" />
        </svg>
        <span style={{ fontSize: 11 }}>Texte</span>
      </button>
      <button
        type="button"
        className={`${base}${voiceMode ? " cp-btn-primary" : " cp-btn-ghost"}`}
        style={{ padding: "2px 8px" }}
        onClick={() => onChange(true)}
        aria-pressed={voiceMode}
        title="Mode vocal : parlez, la réponse est lue à voix haute"
      >
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
          <path d="M11 5 6.5 8.5H4v7h2.5L11 19V5Z" strokeLinejoin="round" />
          <path d="M15 9.5a3.5 3.5 0 0 1 0 5M17.5 7a7 7 0 0 1 0 10" strokeLinecap="round" />
        </svg>
        <span style={{ fontSize: 11 }}>Vocal</span>
      </button>
    </div>
  );
}

/** Panneau du mode vocal : gros bouton micro, transcription affichée,
 *  envoi automatique dès que la parole est reconnue. */
function VoicePanel({ dictation, busy, onStop }: { dictation: DictationState; busy: boolean; onStop: () => void }) {
  const status =
    dictation.state === "recording"
      ? "J'écoute… parlez, puis appuyez pour envoyer"
      : dictation.state === "transcribing"
        ? "transcription…"
        : busy
          ? "réponse en cours — elle sera lue à voix haute"
          : "Appuyez sur le micro et parlez";

  return (
    <div
      style={{
        display: "flex",
        alignItems: "center",
        gap: "var(--space-3)",
        padding: "var(--space-3) var(--space-4)",
      }}
    >
      <span
        className={`cp-msg-status${dictation.error !== null ? " is-danger" : ""}`}
        style={{ flex: 1, minWidth: 0, fontSize: 13 }}
        role={dictation.error !== null ? "alert" : undefined}
      >
        {dictation.error !== null ? dictation.error : status}
      </span>
      {busy && dictation.state === "idle" ? (
        <button type="button" className="cp-btn cp-btn-danger cp-btn-sm" onClick={onStop}>
          Interrompre
        </button>
      ) : (
        <button
          type="button"
          className={dictation.state === "recording" ? "cp-btn cp-btn-danger" : "cp-btn cp-btn-primary"}
          style={{ borderRadius: "var(--radius-full)", width: 44, height: 44, padding: 0, flex: "none" }}
          onClick={dictation.toggle}
          disabled={dictation.state === "transcribing" || (busy && dictation.state === "idle")}
          aria-label={dictation.state === "recording" ? "Arrêter et envoyer" : "Parler"}
        >
          {dictation.state === "transcribing" ? (
            <span className="cp-spinner" aria-hidden />
          ) : dictation.state === "recording" ? (
            <svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden>
              <rect x="7" y="7" width="10" height="10" rx="2" />
            </svg>
          ) : (
            <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
              <rect x="9" y="3" width="6" height="11" rx="3" />
              <path d="M5 11a7 7 0 0 0 14 0M12 18v3" strokeLinecap="round" />
            </svg>
          )}
        </button>
      )}
    </div>
  );
}

/** Bascule « lecture automatique » : chaque réponse est lue à voix
 *  haute dès la fin du tour. */
function AutoReadToggle({
  enabled,
  onToggle,
}: {
  enabled: boolean;
  onToggle: (v: boolean) => void;
}) {
  return (
    <button
      type="button"
      className={`cp-btn cp-btn-ghost cp-btn-sm${enabled ? " is-active" : ""}`}
      style={{
        width: 28,
        height: 24,
        padding: 0,
        flex: "none",
        ...(enabled ? { color: "var(--accent)" } : {}),
      }}
      onClick={() => onToggle(!enabled)}
      aria-pressed={enabled}
      aria-label={enabled ? "Désactiver la lecture automatique" : "Lire automatiquement les réponses"}
      title={enabled ? "Lecture automatique activée" : "Lire automatiquement les réponses"}
    >
      <svg
        viewBox="0 0 24 24"
        width="14"
        height="14"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.8"
        aria-hidden
      >
        <path d="M11 5 6.5 8.5H4v7h2.5L11 19V5Z" strokeLinejoin="round" />
        {enabled ? (
          <path d="M15 9.5a3.5 3.5 0 0 1 0 5M17.5 7a7 7 0 0 1 0 10" strokeLinecap="round" />
        ) : (
          <path d="m15 9.5 5 5m0-5-5 5" strokeLinecap="round" />
        )}
      </svg>
    </button>
  );
}
