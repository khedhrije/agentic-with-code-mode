// Administration des modèles IA : hooks TanStack Query. Les
// fournisseurs sont déclarés en code et exposés en lecture seule.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { http } from "./http";

export interface LLMProviderSummary {
  name: string;
  base_url: string;
  api_key_masked: string;
}

export interface LLMModel {
  id: string;
  provider: string;
  model_id: string;
  label: string;
  enabled: boolean;
  max_tokens: number;
  /** Prix USD / 1M jetons, hors pleine heure. */
  price_input_hit: number;
  price_input_miss: number;
  price_output: number;
  peak_multiplier: number;
  created_at: string;
  is_active?: boolean;
}

export interface AdminLLM {
  providers: LLMProviderSummary[];
  models: LLMModel[];
  active_model: string | null;
}

const adminKeys = {
  llm: ["admin", "llm"] as const,
  models: ["llm", "models"] as const,
};

/** Page d'administration : registre de fournisseurs (code) + modèles. */
export function useAdminLLM() {
  return useQuery({
    queryKey: adminKeys.llm,
    staleTime: 5_000,
    queryFn: async (): Promise<AdminLLM> => http<AdminLLM>("/api/admin/llm"),
  });
}

/** Sélecteur du chat : modèles activés + modèle actif. */
export function useLLMModels() {
  return useQuery({
    queryKey: adminKeys.models,
    staleTime: 10_000,
    queryFn: async (): Promise<{ models: LLMModel[]; active_model: string | null }> =>
      http<{ models: LLMModel[]; active_model: string | null }>("/api/llm/models"),
  });
}

export function useCreateModel() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: {
      provider: string;
      model_id: string;
      label?: string;
      max_tokens?: number;
    } & ModelPricing) =>
      http<unknown>("/api/admin/llm/models", {
        method: "POST",
        body: JSON.stringify(body),
      }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: adminKeys.llm });
      void client.invalidateQueries({ queryKey: adminKeys.models });
    },
  });
}

export function useToggleModel() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, enabled }: { id: string; enabled: boolean }) =>
      http<unknown>(`/api/admin/llm/models/${encodeURIComponent(id)}`, {
        method: "PATCH",
        body: JSON.stringify({ enabled }),
      }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: adminKeys.llm });
      void client.invalidateQueries({ queryKey: adminKeys.models });
    },
  });
}

export interface ModelPricing {
  price_input_hit?: number;
  price_input_miss?: number;
  price_output?: number;
  peak_multiplier?: number;
}

export function useUpdateModel() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({
      id,
      label,
      max_tokens,
      enabled,
      ...pricing
    }: {
      id: string;
      label?: string;
      max_tokens?: number;
      enabled?: boolean;
    } & ModelPricing) =>
      http<unknown>(`/api/admin/llm/models/${encodeURIComponent(id)}`, {
        method: "PATCH",
        body: JSON.stringify({ label, max_tokens, enabled, ...pricing }),
      }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: adminKeys.llm });
      void client.invalidateQueries({ queryKey: adminKeys.models });
    },
  });
}

export function useDeleteModel() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      http<unknown>(`/api/admin/llm/models/${encodeURIComponent(id)}`, {
        method: "DELETE",
      }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: adminKeys.llm });
      void client.invalidateQueries({ queryKey: adminKeys.models });
    },
  });
}

export function useActivateModel() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      http<unknown>(`/api/admin/llm/models/${encodeURIComponent(id)}/activate`, {
        method: "POST",
      }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: adminKeys.llm });
      void client.invalidateQueries({ queryKey: adminKeys.models });
    },
  });
}
