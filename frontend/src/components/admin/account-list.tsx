import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { SearchIcon, UsersIcon } from "lucide-react";
import { useId, useState } from "react";

import { AccountItem } from "@/components/admin/account-item";
import { InfiniteList } from "@/components/infinite-list";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { accountsQuery } from "@/lib/admin-api";
import type { AccountFilters } from "@/lib/admin-api";

const roles = [
  { value: "all", label: "Semua" },
  { value: "user", label: "User" },
  { value: "merchant", label: "Merchant" },
  { value: "admin", label: "Admin" },
] as const;

/** Batas backend untuk `q` (panjang maksimal email). */
const EMAIL_QUERY_MAX = 254;

/** Filter dari URL; nilai yang tidak dikenal diabaikan, bukan dikirim ke backend. */
function useAccountFilters() {
  const { get, update } = useUrlFilters<"role" | "q">();
  const role = roles.find((r) => r.value === get("role"))?.value ?? "all";
  const filters: AccountFilters = {
    role: role === "all" ? "" : role,
    q: get("q").trim().toLowerCase().slice(0, EMAIL_QUERY_MAX),
  };
  return { role, filters, update };
}

/**
 * Kotak cari email. Dikirim saat Enter/"Cari", bukan setiap ketikan, supaya tidak ada satu request
 * per huruf. Isinya disimpan lokal sampai dikirim; `key` di pemakai mengisi ulang dari URL.
 */
function EmailSearch({
  initial,
  onSearch,
}: {
  initial: string;
  onSearch: (q: string) => void;
}) {
  const [text, setText] = useState(initial);
  const id = useId();
  return (
    <form
      role="search"
      className="flex flex-col gap-1.5"
      onSubmit={(e) => {
        e.preventDefault();
        onSearch(text.trim());
      }}
    >
      <Label htmlFor={id}>Cari email</Label>
      <div className="flex gap-2">
        <Input
          id={id}
          type="search"
          autoComplete="off"
          maxLength={EMAIL_QUERY_MAX}
          placeholder="budi@ atau @example.com"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
          }}
          className="max-w-xs"
        />
        <Button type="submit" variant="outline">
          <SearchIcon aria-hidden />
          Cari
        </Button>
      </div>
    </form>
  );
}

/** Semua akun platform dengan filter role + cari email di URL (`?role=merchant&q=toko`). */
export function AccountList() {
  const { role, filters, update } = useAccountFilters();
  const query = useInfiniteQuery({
    ...accountsQuery(filters),
    placeholderData: keepPreviousData,
  });
  const active = filters.role !== "" || filters.q !== "";
  const reset = () => {
    update({ role: "", q: "" });
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-3">
        <ToggleGroup
          type="single"
          variant="outline"
          size="sm"
          aria-label="Role akun"
          className="flex-wrap justify-start"
          value={role}
          onValueChange={(value) => {
            // Klik ulang role yang aktif mengirim "" → kembali ke "Semua".
            update({ role: value === "all" ? "" : value });
          }}
        >
          {roles.map((r) => (
            <ToggleGroupItem key={r.value} value={r.value}>
              {r.label}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <div className="flex flex-wrap items-end gap-3">
          <EmailSearch
            key={filters.q}
            initial={filters.q}
            onSearch={(q) => {
              update({ q });
            }}
          />
          {active && (
            <Button variant="ghost" size="sm" onClick={reset}>
              Reset filter
            </Button>
          )}
        </div>
      </div>

      <InfiniteList
        query={query}
        label="Daftar akun"
        errorTitle="Daftar akun gagal dimuat"
        skeleton={
          <div aria-label="Memuat akun" className="flex flex-col gap-3">
            {Array.from({ length: 4 }, (_, i) => (
              <Skeleton key={i} className="h-16" />
            ))}
          </div>
        }
        empty={
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <UsersIcon />
              </EmptyMedia>
              <EmptyTitle>Tidak ada akun</EmptyTitle>
              <EmptyDescription>
                {active
                  ? "Tidak ada akun yang cocok dengan filter ini."
                  : "Belum ada akun terdaftar."}
              </EmptyDescription>
            </EmptyHeader>
            {active && (
              <EmptyContent>
                <Button variant="outline" size="sm" onClick={reset}>
                  Reset filter
                </Button>
              </EmptyContent>
            )}
          </Empty>
        }
      >
        {(a) => <AccountItem key={a.id} account={a} />}
      </InfiniteList>
    </div>
  );
}
