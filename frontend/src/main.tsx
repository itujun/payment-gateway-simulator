import { QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter } from "react-router";
import { RouterProvider } from "react-router/dom";

import "./index.css";
import { bindSessionToCache, createQueryClient } from "@/lib/query-client";
import { routes } from "@/routes";

const router = createBrowserRouter(routes);
const queryClient = createQueryClient();
// Cache data server dibuang setiap kali sesi berakhir atau berganti user.
bindSessionToCache(queryClient);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
