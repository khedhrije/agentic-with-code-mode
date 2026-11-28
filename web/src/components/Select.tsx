import { useEffect, useRef, useState } from "react";

export interface SelectOption {
  value: string;
  /** Libellé principal de l'option. */
  label: string;
  /** Texte secondaire affiché sous le libellé. */
  hint?: string;
  /** Badge aligné à droite (ex. « défaut »). */
  badge?: string;
}

interface SelectProps {
  options: SelectOption[];
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  /** field = contrôle de formulaire pleine largeur ; compact = bouton
   *  inline (barre de saisie). */
  variant?: "field" | "compact";
  /** Côté d'ouverture du menu : bottom (défaut) ou top (éléments en bas
   *  de page, ex. compositeur). */
  placement?: "bottom" | "top";
  /** Alignement horizontal du menu. */
  align?: "left" | "right";
  disabled?: boolean;
  ariaLabel?: string;
  title?: string;
  /** Icône affichée avant le libellé (déclencheur compact). */
  icon?: React.ReactNode;
}

/** Sélecteur custom (menu Corpus) : jamais de <select> natif. Fermeture
 *  par Échap et clic extérieur ; navigation clavier ↑ ↓ puis Entrée. */
export function Select({
  options,
  value,
  onChange,
  placeholder = "Choisir…",
  variant = "field",
  placement = "bottom",
  align = "left",
  disabled = false,
  ariaLabel,
  title,
  icon,
}: SelectProps) {
  const [open, setOpen] = useState(false);
  const [focusIndex, setFocusIndex] = useState(-1);
  const ref = useRef<HTMLDivElement | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);

  const selectedIndex = options.findIndex((o) => o.value === value);
  const selected = selectedIndex >= 0 ? options[selectedIndex] : undefined;
  const label = selected?.label ?? placeholder;

  useEffect(() => {
    if (!open) return;
    const onClick = (e: MouseEvent) => {
      if (ref.current !== null && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onClick);
    return () => document.removeEventListener("mousedown", onClick);
  }, [open]);

  useEffect(() => {
    if (open) setFocusIndex(selectedIndex);
  }, [open, selectedIndex]);

  const choose = (index: number) => {
    const option = options[index];
    if (option === undefined) return;
    onChange(option.value);
    setOpen(false);
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (disabled) return;
    if (!open) {
      if (e.key === "Enter" || e.key === " " || e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        setOpen(true);
      }
      return;
    }
    switch (e.key) {
      case "Escape":
        e.preventDefault();
        setOpen(false);
        break;
      case "ArrowDown":
        e.preventDefault();
        setFocusIndex((i) => (i + 1) % Math.max(options.length, 1));
        break;
      case "ArrowUp":
        e.preventDefault();
        setFocusIndex((i) => (i <= 0 ? options.length - 1 : i - 1));
        break;
      case "Enter":
        e.preventDefault();
        if (focusIndex >= 0) choose(focusIndex);
        break;
    }
  };

  const menuStyle: React.CSSProperties =
    placement === "top" ? { top: "auto", bottom: "calc(100% + 4px)" } : { top: "calc(100% + 4px)" };
  if (align === "right") menuStyle.left = "auto";
  if (options.length > 10) menuStyle.maxHeight = 320;

  const isField = variant === "field";

  return (
    <div
      ref={ref}
      style={{ position: "relative", display: isField ? "block" : "inline-flex", width: isField ? "100%" : undefined }}
      onKeyDown={onKeyDown}
    >
      <button
        type="button"
        role="combobox"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={ariaLabel}
        title={title}
        disabled={disabled || options.length === 0}
        className={isField ? "cp-field" : "cp-btn cp-btn-ghost cp-btn-sm"}
        style={{
          display: isField ? "flex" : "inline-flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 8,
          textAlign: "left",
          cursor: "pointer",
          width: "100%",
          ...(!isField ? { fontSize: 12 } : {}),
        }}
        onClick={() => setOpen((v) => !v)}
      >
        {icon !== undefined && (
          <span style={{ display: "inline-flex", flex: "none" }} aria-hidden>
            {icon}
          </span>
        )}
        <span
          style={{
            overflow: "hidden",
            textOverflow: "ellipsis",
            whiteSpace: "nowrap",
            color: selected === undefined ? "var(--ink-subtle)" : "inherit",
          }}
        >
          {label}
        </span>
        <span className="cp-menu-chev" aria-hidden style={{ flex: "none" }}>
          <svg
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.8"
            width="14"
            height="14"
            aria-hidden
          >
            <path
              d={open ? "m6 15 6-6 6 6" : "m6 9 6 6 6-6"}
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
        </span>
      </button>

      {open && (
        <div
          ref={listRef}
          className={`cp-menu${align === "right" ? " cp-menu-right" : ""}`}
          role="listbox"
          aria-label={ariaLabel}
          style={menuStyle}
        >
          {options.map((option, index) => {
            const isSelected = option.value === value;
            const isFocused = index === focusIndex;
            return (
              <button
                key={option.value}
                type="button"
                className="cp-menu-item cp-menu-item-row"
                role="option"
                aria-selected={isSelected}
                onMouseEnter={() => setFocusIndex(index)}
                onClick={() => choose(index)}
                style={isFocused && !isSelected ? { background: "var(--surface-sunken)" } : undefined}
              >
                {isSelected ? (
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" aria-hidden>
                    <path d="m5 12 5 5 9-10" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                ) : (
                  <svg viewBox="0 0 24 24" fill="none" aria-hidden width="16" height="16">
                    <circle cx="12" cy="12" r="1.5" />
                  </svg>
                )}
                <span style={{ display: "flex", flexDirection: "column", alignItems: "flex-start", gap: 0 }}>
                  <span className="cp-menu-label">{option.label}</span>
                  {option.hint !== undefined && <span className="cp-menu-hint">{option.hint}</span>}
                </span>
                {option.badge !== undefined && (
                  <span className="cp-badge" style={{ marginLeft: "auto" }}>
                    {option.badge}
                  </span>
                )}
              </button>
            );
          })}
          {options.length === 0 && (
            <span className="cp-menu-hint" style={{ padding: "6px var(--space-2)" }}>
              aucune option
            </span>
          )}
        </div>
      )}
    </div>
  );
}
