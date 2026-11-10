import { useState } from "react";
import { Button } from "@/components/ui/button";

// Halaman sementara sampai routing dibuat: membuktikan Tailwind, shadcn/ui,
// dan proxy Vite ke Go API sudah tersambung.
type ApiStatus = "unknown" | "checking" | "up" | "down";

const statusLabel: Record<ApiStatus, string> = {
  unknown: "Belum dicek",
  checking: "Mengecek...",
  up: "API aktif",
  down: "API tidak terjangkau",
};

function App() {
  const [status, setStatus] = useState<ApiStatus>("unknown");

  async function checkHealth() {
    setStatus("checking");
    try {
      const res = await fetch("/api/v1/health");
      setStatus(res.ok ? "up" : "down");
    } catch {
      setStatus("down");
    }
  }

  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-6 p-6">
      <h1 className="text-3xl font-semibold tracking-tight">PayWaySim</h1>
      <p className="text-muted-foreground">Status: {statusLabel[status]}</p>
      <Button onClick={checkHealth} disabled={status === "checking"}>
        Cek API
      </Button>
    </main>
  );
}

export default App;
