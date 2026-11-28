// Enveloppe fetch : base URL configurable, erreurs typées, JSON et 204.

const configuredBase = import.meta.env.VITE_API_BASE_URL;

export const API_BASE_URL = (
  configuredBase !== undefined && configuredBase.trim() !== ""
    ? configuredBase.trim()
    : "http://localhost:8180"
).replace(/\/+$/, "");

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

export function apiUrl(path: string): string {
  return `${API_BASE_URL}${path.startsWith("/") ? path : `/${path}`}`;
}

/** Vrai si l'erreur indique un endpoint non livré (404/501) plutôt qu'une panne. */
export function isUnavailableError(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 404 || error.status === 501);
}

export function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message;
  return "erreur inconnue";
}

export async function http<T>(path: string, init: RequestInit = {}): Promise<T> {
  let response: Response;
  try {
    response = await fetch(apiUrl(path), {
      ...init,
      headers: {
        Accept: "application/json",
        ...(init.body !== undefined ? { "Content-Type": "application/json" } : {}),
        ...init.headers,
      },
    });
  } catch (cause) {
    throw new ApiError(0, `API injoignable — ${errorMessage(cause)}`);
  }

  if (!response.ok) {
    let message = `erreur HTTP ${response.status}`;
    try {
      const text = await response.text();
      if (text.trim() !== "") {
        message = text.trim().slice(0, 300);
        try {
          const parsed: unknown = JSON.parse(text);
          if (
            typeof parsed === "object" && parsed !== null && "error" in parsed &&
            typeof (parsed as { error: unknown }).error === "string"
          ) {
            message = (parsed as { error: string }).error;
          }
        } catch {
          // corps non JSON : on garde le texte brut
        }
      }
    } catch {
      // corps illisible : message par défaut
    }
    throw new ApiError(response.status, message);
  }

  if (response.status === 204) {
    return undefined as T;
  }
  const text = await response.text();
  if (text.trim() === "") {
    return undefined as T;
  }
  try {
    return JSON.parse(text) as T;
  } catch {
    throw new ApiError(response.status, "réponse non JSON");
  }
}
