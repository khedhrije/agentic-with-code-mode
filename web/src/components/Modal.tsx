import { useEffect, type ReactNode } from "react";
import { createPortal } from "react-dom";

interface ModalProps {
  title: string;
  description?: string;
  size?: "sm" | "md" | "lg";
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
}

/** Modale Corpus : portail, fermeture par Échap et clic sur l'overlay. */
export function Modal({ title, description, size = "md", onClose, children, footer }: ModalProps) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return createPortal(
    <div className="cp-overlay" role="presentation" onClick={onClose}>
      <div
        className={`cp-modal cp-modal-${size}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby="modal-title"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="cp-modal-head">
          <div>
            <h2 id="modal-title" className="cp-modal-title">
              {title}
            </h2>
            {description !== undefined && <p className="cp-modal-desc">{description}</p>}
          </div>
        </div>
        <div className="cp-modal-body">{children}</div>
        {footer !== undefined && <div className="cp-modal-foot">{footer}</div>}
      </div>
    </div>,
    document.body,
  );
}
