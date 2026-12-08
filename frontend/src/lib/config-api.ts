import { queryOptions, useQuery } from "@tanstack/react-query";

import { api } from "@/lib/api-client";

/** `GET /api/v1/config`: fitur opsional yang terpasang di server ini (T3.3a). */
export interface AppConfig {
  features: {
    simulated_topup: boolean;
    midtrans_topup: boolean;
  };
}

export type Feature = keyof AppConfig["features"];

export const configKeys = { all: ["config"] as const };

export const configQuery = () =>
  queryOptions({
    queryKey: configKeys.all,
    // Publik, tanpa login: tidak perlu access token.
    queryFn: ({ signal }) => api<AppConfig>("/config", { auth: false, signal }),
    // Sama dengan `max-age` backend: nilai hanya berubah saat server restart.
    staleTime: 60_000,
  });

/**
 * `true` hanya bila server memastikan fitur menyala. Selama memuat atau bila gagal, tombolnya
 * disembunyikan. Ini hanya untuk tampilan: route yang mati tetap dijawab 404 oleh backend.
 */
export function useFeature(feature: Feature): boolean {
  const { data } = useQuery(configQuery());
  return data?.features[feature] === true;
}
