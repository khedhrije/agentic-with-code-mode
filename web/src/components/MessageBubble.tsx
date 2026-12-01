import type { DisplayMessage } from "../api/types";
import { MarkdownContent } from "./CodeBlock";
import { HowIDidItPanel } from "./HowIDidItPanel";

/** Message terminé : question de l'utilisateur ou réponse de l'assistant. */
/** Message du fil : question utilisateur ou réponse assistant (avec
 *  lecture vocale via TTS). */
export function MessageBubble({ message }: { message: DisplayMessage }) {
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


