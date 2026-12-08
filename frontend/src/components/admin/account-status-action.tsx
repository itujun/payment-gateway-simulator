import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { Button } from "@/components/ui/button";
import {
  adminKeys,
  patchAccountPages,
  setAccountStatus,
} from "@/lib/admin-api";
import type { AdminAccount } from "@/lib/admin-api";
import type { CursorPage } from "@/lib/api-client";
import { ErrorCode, isApiError } from "@/lib/api-error";
import type { InfiniteData } from "@tanstack/react-query";

/**
 * Aktifkan / nonaktifkan satu akun. Menonaktifkan butuh konfirmasi karena langsung berdampak:
 * pemilik akun tidak bisa login atau bertransaksi lagi dan semua sesinya dicabut. Mengaktifkan
 * tidak merusak apa pun, jadi tanpa konfirmasi. Akun admin tidak bisa diubah dari panel
 * (backend `ADMIN_ACCOUNT_PROTECTED`), jadi tombolnya tidak ditampilkan.
 */
export function AccountStatusAction({ account }: { account: AdminAccount }) {
  const [confirming, setConfirming] = useState(false);
  const queryClient = useQueryClient();

  const change = useMutation({
    mutationFn: (isActive: boolean) => setAccountStatus(account.id, isActive),
    onSuccess: (status) => {
      setConfirming(false);
      // Jawaban server ditempel ke semua daftar akun yang sudah dimuat (filter apa pun), tanpa
      // membaca ulang semua halaman.
      queryClient.setQueriesData<InfiniteData<CursorPage<AdminAccount>>>(
        { queryKey: adminKeys.accounts() },
        (data) => patchAccountPages(data, status),
      );
    },
    onError: (err) => {
      if (isApiError(err, ErrorCode.UserNotFound)) {
        // Akun di daftar sudah tidak ada: daftar dibaca ulang.
        void queryClient.invalidateQueries({ queryKey: adminKeys.accounts() });
      }
    },
  });

  if (account.role === "admin") return null;

  const error = change.isError && (
    <p role="alert" className="text-sm text-destructive">
      {isApiError(change.error)
        ? change.error.message
        : "Status gagal diubah. Coba lagi."}
    </p>
  );

  if (!account.is_active) {
    return (
      <div className="flex flex-col items-start gap-2">
        {error}
        <Button
          size="sm"
          variant="outline"
          disabled={change.isPending}
          onClick={() => {
            change.mutate(true);
          }}
        >
          {change.isPending ? "Menyimpan..." : "Aktifkan"}
        </Button>
      </div>
    );
  }

  if (!confirming) {
    return (
      <div className="flex flex-col items-start gap-2">
        {error}
        <Button
          size="sm"
          variant="outline"
          onClick={() => {
            change.reset();
            setConfirming(true);
          }}
        >
          Nonaktifkan
        </Button>
      </div>
    );
  }

  return (
    <div
      role="group"
      aria-label={`Konfirmasi nonaktifkan ${account.email}`}
      className="flex flex-col gap-2 rounded-md border p-3"
    >
      <p className="text-sm">
        Nonaktifkan <b className="break-all">{account.email}</b>? Akun ini tidak
        bisa login atau bertransaksi, dan semua sesinya langsung dicabut.
        {account.role === "merchant" &&
          " Invoice-nya tidak bisa dibayar selama nonaktif."}
      </p>
      {error}
      <div className="flex flex-wrap gap-2">
        <Button
          size="sm"
          variant="destructive"
          disabled={change.isPending}
          onClick={() => {
            change.mutate(false);
          }}
        >
          {change.isPending ? "Menyimpan..." : "Ya, nonaktifkan"}
        </Button>
        <Button
          size="sm"
          variant="outline"
          disabled={change.isPending}
          onClick={() => {
            change.reset();
            setConfirming(false);
          }}
        >
          Batal
        </Button>
      </div>
    </div>
  );
}
