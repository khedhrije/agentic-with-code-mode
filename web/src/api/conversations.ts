// Requêtes et hooks TanStack Query pour les conversations.
// Pagination par scroll infini : les conversations chargent plus en
// scrollant dans le panneau latéral, les messages en scrollant vers le haut.

import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { http } from "./http";
import type { Conversation, MessagesResponse } from "./types";

export const conversationKeys = {
  all: ["conversations"] as const,
  messages: (id: string) => ["conversations", id, "messages"] as const,
};

export const CONVERSATION_PAGE_SIZE = 20;
export const MESSAGE_PAGE_SIZE = 50;

// ── Conversations : infinite scroll ────────────────────────────────────────

interface ConversationPage {
  conversations: Conversation[];
  total: number;
  limit: number;
  offset: number;
}

export function useConversations() {
  return useInfiniteQuery({
    queryKey: conversationKeys.all,
    staleTime: 10_000,
    initialPageParam: 0,
    queryFn: async ({ pageParam }): Promise<ConversationPage> => {
      const offset = pageParam as number;
      const data = await http<ConversationPage>(
        `/api/conversations?limit=${CONVERSATION_PAGE_SIZE}&offset=${offset}`,
      );
      return data;
    },
    getNextPageParam: (lastPage) => {
      const next = lastPage.offset + lastPage.limit;
      return next < lastPage.total ? next : undefined;
    },
    select: (result) => ({
      pages: result.pages,
      pageParams: result.pageParams,
      items: result.pages.flatMap((p) => p.conversations ?? []),
      total: result.pages[0]?.total ?? 0,
    }),
  });
}

/** Coût LLM cumulé de la conversation (badge d'en-tête). */
export function useConversationCost(conversationId: string | undefined) {
  return useQuery({
    queryKey: ["conversations", conversationId, "cost"],
    enabled: conversationId !== undefined,
    staleTime: 5_000,
    queryFn: async (): Promise<number> => {
      const data = await http<{ conversation: Conversation; cost_usd: number }>(
        `/api/conversations/${encodeURIComponent(conversationId!)}`,
      );
      return data.cost_usd ?? 0;
    },
  });
}

export function useCreateConversation() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (title: string | undefined): Promise<Conversation> => {
      const body = title === undefined || title.trim() === "" ? "{}" : JSON.stringify({ title });
      return http<Conversation>("/api/conversations", { method: "POST", body });
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: conversationKeys.all });
    },
  });
}

export function usePinConversation() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, pinned }: { id: string; pinned: boolean }) =>
      http<{ id: string; pinned: boolean }>(`/api/conversations/${encodeURIComponent(id)}`, {
        method: "PATCH",
        body: JSON.stringify({ pinned }),
      }),
    onSuccess: () => void client.invalidateQueries({ queryKey: conversationKeys.all }),
  });
}

export function useDeleteConversation() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (id: string): Promise<void> => {
      await http<void>(`/api/conversations/${encodeURIComponent(id)}`, { method: "DELETE" });
    },
    onSuccess: (_data, id) => {
      client.removeQueries({ queryKey: conversationKeys.messages(id) });
      void client.invalidateQueries({ queryKey: conversationKeys.all });
    },
  });
}

// ── Messages : dernière page (les plus récents) ────────────────────────────

interface MessagePage {
  messages: MessagesResponse["messages"];
  total: number;
  limit: number;
  offset: number;
}

export function useMessages(conversationId: string | undefined) {
  return useQuery({
    queryKey:
      conversationId === undefined
        ? ["conversations", "-", "messages"]
        : conversationKeys.messages(conversationId),
    enabled: conversationId !== undefined,
    retry: false,
    staleTime: 5_000,
    queryFn: async (): Promise<MessagePage> => {
      const id = conversationId!;
      return http<MessagePage>(
        `/api/conversations/${encodeURIComponent(id)}/messages?limit=${MESSAGE_PAGE_SIZE}&offset=0`,
      );
    },
  });
}
