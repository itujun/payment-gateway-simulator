import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { configure, render } from "@testing-library/react";
import { StrictMode } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { onTestFinished } from "vitest";

import { bindSessionToCache } from "@/lib/query-client";
import { routes } from "@/routes";

// Halaman di-lazy-load: impor pertama sebuah halaman di test ikut menunggu Vite mengompilasi
// filenya (bisa lebih dari 1 detik saat banyak file test jalan bersamaan). Batas bawaan `findBy`
// 1 detik terlalu ketat; 3 detik tetap di bawah timeout test Vitest (5 detik), supaya pesan
// "tidak ditemukan" yang muncul, bukan timeout test.
configure({ asyncUtilTimeout: 3000 });

/**
 * Membuka app di `path`, seperti user mengetik alamat lalu menekan Enter. Rakitannya sama
 * dengan main.tsx, tetapi setiap test mendapat QueryClient baru (cache tidak bocor antar test)
 * tanpa retry otomatis (kegagalan langsung terlihat; aturan retry diuji di query-client.test.ts).
 * `strict` membungkus StrictMode seperti main.tsx: effect jalan dua kali.
 */
export function renderApp(path: string, { strict = false } = {}) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  onTestFinished(bindSessionToCache(queryClient));

  const app = (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  );
  render(strict ? <StrictMode>{app}</StrictMode> : app);
  return { router, queryClient };
}
