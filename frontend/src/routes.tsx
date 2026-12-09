import type { ComponentType } from "react";
import { Navigate } from "react-router";
import type { RouteObject } from "react-router";

import {
  LoadingScreen,
  NotFoundPage,
  RouteErrorPage,
} from "@/components/status-screens";
import { PublicOnly, RequireRole, SessionRestore } from "@/routes/guards";

/**
 * Halaman di-lazy-load: kodenya dipecah ke file JS sendiri dan baru diunduh saat halaman itu
 * dibuka, jadi bundle awal tidak memuat halaman role lain atau library form (Zod, react-hook-form).
 */
function page(load: () => Promise<ComponentType>) {
  return async () => ({ Component: await load() });
}

// Satu daftar route untuk browser (main.tsx) dan test (createMemoryRouter).
export const routes: RouteObject[] = [
  {
    path: "/",
    element: <SessionRestore />,
    errorElement: <RouteErrorPage />,
    // Tampil saat alamat pertama yang dibuka adalah halaman lazy yang kodenya belum terunduh.
    hydrateFallbackElement: <LoadingScreen />,
    children: [
      // `/` → /login; PublicOnly yang mengalihkan user yang sudah login ke dashboard-nya.
      { index: true, element: <Navigate to="/login" replace /> },
      {
        element: <PublicOnly />,
        children: [
          {
            path: "login",
            lazy: page(() => import("@/routes/login").then((m) => m.LoginPage)),
          },
          {
            path: "register",
            lazy: page(() =>
              import("@/routes/register").then((m) => m.RegisterPage),
            ),
          },
        ],
      },
      {
        path: "user",
        element: <RequireRole role="user" />,
        children: [
          {
            index: true,
            lazy: page(() =>
              import("@/routes/user/dashboard").then(
                (m) => m.UserDashboardPage,
              ),
            ),
          },
          {
            path: "topup",
            lazy: page(() =>
              import("@/routes/user/topup").then((m) => m.TopupPage),
            ),
          },
          {
            // MIDTRANS_FINISH_URL: browser kembali ke sini setelah Snap.
            path: "topups/finish",
            lazy: page(() =>
              import("@/routes/user/topup-finish").then(
                (m) => m.TopupFinishPage,
              ),
            ),
          },
          {
            path: "transfer",
            lazy: page(() =>
              import("@/routes/user/transfer").then((m) => m.TransferPage),
            ),
          },
        ],
      },
      {
        // Halaman bayar milik role user di luar /user: alamatnya `checkout_url` dari backend.
        // Tanpa path di layout ini, jadi `/pay` tanpa ID jatuh ke 404.
        element: <RequireRole role="user" />,
        children: [
          {
            path: "pay/:id",
            lazy: page(() =>
              import("@/routes/pay").then((m) => m.CheckoutPage),
            ),
          },
        ],
      },
      {
        path: "merchant",
        element: <RequireRole role="merchant" />,
        children: [
          {
            index: true,
            lazy: page(() =>
              import("@/routes/merchant/dashboard").then(
                (m) => m.MerchantDashboardPage,
              ),
            ),
          },
          {
            path: "payments/new",
            lazy: page(() =>
              import("@/routes/merchant/new-payment").then(
                (m) => m.NewPaymentPage,
              ),
            ),
          },
        ],
      },
      {
        path: "admin",
        element: <RequireRole role="admin" />,
        children: [
          {
            index: true,
            lazy: page(() =>
              import("@/routes/admin/accounts").then(
                (m) => m.AdminAccountsPage,
              ),
            ),
          },
          {
            path: "transactions",
            lazy: page(() =>
              import("@/routes/admin/transactions").then(
                (m) => m.AdminTransactionsPage,
              ),
            ),
          },
          {
            path: "webhooks",
            lazy: page(() =>
              import("@/routes/admin/webhooks").then(
                (m) => m.AdminWebhooksPage,
              ),
            ),
          },
        ],
      },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
];
