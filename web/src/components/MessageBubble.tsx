import { useCallback, useEffect, useRef, useState } from "react";
import type { DisplayMessage } from "../api/types";
import { MarkdownContent } from "./CodeBlock";
import { synthesizeSpeech } from "../api/voice";
import { HowIDidItPanel } from "./HowIDidItPanel";

/** Message terminé : question de l'utilisateur ou réponse de l'assistant. */
/** Message du fil : question utilisateur ou réponse assistant (avec
 *  lecture vocale via TTS). */
export function MessageBubble({ message, conversationId }: { message: DisplayMessage; conversationId?: string }) {
  if (message.role === "user") {
    return (
      <div className="cp-msg cp-msg-user">
        <span className="cp-avatar cp-avatar-sm" aria-hidden>
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6">
            <circle cx="12" cy="8" r="4" />
            <path d="M4 21c1.5-4 4.5-6 8-6s6.5 2 8 6" strokeLinecap="round" />
          </svg>
        </span>
        <div className="cp-msg-main">
          <div className="cp-msg-body">{message.content}</div>
        </div>
      </div>
    );
  }

  const empty = message.content.trim() === "";

  return (
    <div className="cp-msg cp-msg-has-avatar">
      <span className="cp-avatar cp-avatar-assistant" aria-hidden>
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
          <path d="m8 6-5 6 5 6M16 6l5 6-5 6" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </span>
      <div className="cp-msg-main">
        <div className="cp-msg-head">
          <span className="cp-msg-name">Assistant</span>
          <SpeakButton text={message.content} conversationId={conversationId} />
        </div>
        <div className="cp-msg-body">
          {message.errorMessage !== undefined && (
            <div className="cp-alert cp-alert-danger">
              <span className="cp-alert-title">Échec du tour</span>
              <p>{message.errorMessage}</p>
            </div>
          )}
          {empty && message.errorMessage === undefined && (
            <p className="cp-msg-status">(réponse vide)</p>
          )}
          {!empty && <MarkdownContent text={message.content} />}
          {message.aborted === true && !empty && (
            <p className="cp-msg-status">tour interrompu — réponse partielle</p>
          )}
          {message.trace != null && <HowIDidItPanel trace={message.trace} />}
        </div>
      </div>
    </div>
  );
}


/** Bouton lecture : synthétise la réponse (TTS) et la joue. Le second
 *  clic arrête. L'URL d'objet est révoquée à l'arrêt. */
function SpeakButton({ text, conversationId }: { text: string; conversationId?: string }) {
  const [state, setState] = useState<"idle" | "loading" | "playing">("idle");
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const urlRef = useRef<string | null>(null);

  const stop = useCallback(() => {
    audioRef.current?.pause();
    if (audioRef.current !== null) audioRef.current.currentTime = 0;
    if (urlRef.current !== null) {
      URL.revokeObjectURL(urlRef.current);
      urlRef.current = null;
    }
    setState("idle");
  }, []);

  useEffect(() => stop, [stop]);

  const play = async () => {
    if (state === "playing") {
      stop();
      return;
    }
    if (text.trim() === "") return;
    setState("loading");
    try {
      const url = await synthesizeSpeech(text, undefined, conversationId);
      urlRef.current = url;
      const audio = new Audio(url);
      audioRef.current = audio;
      audio.onended = stop;
      audio.onerror = stop;
      await audio.play();
      setState("playing");
    } catch {
      setState("idle");
    }
  };

  return (
    <button
      type="button"
      className="cp-btn cp-btn-ghost cp-btn-sm"
      style={{ width: 28, height: 24, padding: 0, flex: "none" }}
      onClick={() => void play()}
      disabled={state === "loading" || text.trim() === ""}
      aria-label={state === "playing" ? "Arrêter la lecture" : "Lire la réponse à voix haute"}
      title={state === "playing" ? "Arrêter la lecture" : "Lire à voix haute"}
    >
      {state === "loading" ? (
        <span className="cp-spinner" aria-hidden style={{ width: 12, height: 12 }} />
      ) : state === "playing" ? (
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
          <rect x="7" y="6" width="3.5" height="12" rx="1" />
          <rect x="13.5" y="6" width="3.5" height="12" rx="1" />
        </svg>
      ) : (
        <svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
          <path d="M11 5 6.5 8.5H4v7h2.5L11 19V5Z" strokeLinejoin="round" />
          <path d="M15 9.5a3.5 3.5 0 0 1 0 5M17.5 7a7 7 0 0 1 0 10" strokeLinecap="round" />
        </svg>
      )}
    </button>
  );
}
