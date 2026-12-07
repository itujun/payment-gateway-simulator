import { Navigate } from "react-router";
import type { RouteObject } from "react-router";

import { NotFoundPage, RouteErrorPage } from "@/components/status-screens";
import { PublicOnly, RequireRole, SessionRestore } from "@/routes/guards";
import { LoginPage } from "@/routes/login";
import { PlaceholderPage } from "@/routes/placeholder";
import { RegisterPage } from "@/routes/register";

// Satu daftar route untuk browser (main.tsx) dan test (createMemoryRouter).
export const routes: RouteObject[] = [
  {
    path: "/",
    element: <SessionRestore />,
    errorElement: <RouteErrorPage />,
    children: [
      // `/` → /login; PublicOnly yang mengalihkan user yang sudah login ke dashboard-nya.
      { index: true, element: <Navigate to="/login" replace /> },
      {
        element: <PublicOnly />,
        children: [
          { path: "login", element: <LoginPage /> },
          { path: "register", element: <RegisterPage /> },
        ],
      },
      {
        path: "user",
        element: <RequireRole role="user" />,
        children: [
          {
            index: true,
            element: <PlaceholderPage title="Dashboard User" task="T3.3" />,
          },
        ],
      },
      {
        path: "merchant",
        element: <RequireRole role="merchant" />,
        children: [
          {
            index: true,
            element: <PlaceholderPage title="Dashboard Merchant" task="T3.7" />,
          },
        ],
      },
      {
        path: "admin",
        element: <RequireRole role="admin" />,
        children: [
          {
            index: true,
            element: <PlaceholderPage title="Dashboard Admin" task="T3.10" />,
          },
        ],
      },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
];
