// Catalogue d'outils : recherche et déclarations TypeScript.

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { http } from "./http";
import type { ToolDescribeResponse, ToolsResponse } from "./types";

export function useTools(query: string) {
  const q = query.trim();
  return useQuery({
    queryKey: ["tools", q],
    retry: false,
    staleTime: 30_000,
    placeholderData: keepPreviousData,
    queryFn: async (): Promise<ToolsResponse["tools"]> => {
      const path = q === "" ? "/api/tools?limit=200" : `/api/tools?q=${encodeURIComponent(q)}&limit=200`;
      const data = await http<ToolsResponse>(path);
      return data.tools ?? [];
    },
  });
}

export function useToolDescribe(name: string | null) {
  return useQuery({
    queryKey: ["tools", "describe", name],
    enabled: name !== null,
    retry: false,
    staleTime: 60_000,
    queryFn: async (): Promise<string> => {
      const data = await http<ToolDescribeResponse>(`/api/tools/describe?names=${encodeURIComponent(name ?? "")}`);
      return data.typescript;
    },
  });
}
