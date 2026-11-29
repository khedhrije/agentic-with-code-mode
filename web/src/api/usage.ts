// Consommation : hooks TanStack Query pour la page Profil.

import { useQuery } from "@tanstack/react-query";
import { http } from "./http";

export interface UsageTotals {
  kind: string;
  quantity: number;
  unit: string;
  cost_usd: number;
  events: number;
}

export interface UsageByModel {
  model: string;
  quantity: number;
  cost_usd: number;
}

export interface UsageSummary {
  since: string;
  totals: UsageTotals[];
  by_model: UsageByModel[];
  total: number;
}

export const USAGE_PERIODS = [
  { hours: 24, label: "24 h" },
  { hours: 24 * 7, label: "7 jours" },
  { hours: 24 * 30, label: "30 jours" },
  { hours: 0, label: "Tout" },
] as const;

export function useUsage(hours: number) {
  return useQuery({
    queryKey: ["usage", hours],
    staleTime: 10_000,
    queryFn: async (): Promise<UsageSummary> =>
      http<UsageSummary>(`/api/usage?hours=${hours}`),
  });
}

/** Libellés et quantités lisibles par service. */
export function usageKindLabel(kind: string): { label: string; quantity: string } {
  switch (kind) {
    case "llm":
      return { label: "Modèle IA", quantity: "jetons" };
    case "web_search":
      return { label: "Recherche web", quantity: "requêtes" };
    case "web_fetch":
      return { label: "Lecture de pages", quantity: "requêtes" };
    case "tts":
      return { label: "Synthèse vocale", quantity: "caractères" };
    case "asr":
      return { label: "Transcription", quantity: "secondes" };
    default:
      return { label: kind, quantity: "" };
  }
}

/** Coût USD lisible : micro-coûts en décimales fines. */
export function formatCost(cost: number): string {
  if (cost === 0) return "$0";
  if (cost < 0.01) return `$${cost.toFixed(5)}`;
  if (cost < 1) return `$${cost.toFixed(4)}`;
  return `$${cost.toFixed(2)}`;
}

/** Quantité lisible avec son unité. */
export function formatQuantity(quantity: number, unit: string): string {
  if (unit === "seconds") {
    if (quantity < 90) return `${Math.round(quantity)} s`;
    return `${Math.round(quantity / 60)} min`;
  }
  if (unit === "chars") {
    return `${Math.round(quantity).toLocaleString("fr-FR")} car.`;
  }
  return `${Math.round(quantity).toLocaleString("fr-FR")}`;
}
