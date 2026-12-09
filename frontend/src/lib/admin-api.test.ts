import { describe, expect, it } from "vitest";

import { patchAccountPages, patchPages } from "@/lib/admin-api";
import type { AdminAccount } from "@/lib/admin-api";

function account(id: string, isActive = true): AdminAccount {
  return {
    id,
    email: `${id}@example.com`,
    role: "user",
    is_active: isActive,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
    wallet: null,
    merchant: null,
  };
}

describe("patchAccountPages", () => {
  const a = account("a");
  const b = account("b");
  const c = account("c");
  const data = {
    pages: [
      { data: [a, b], next_cursor: "x" },
      { data: [c], next_cursor: null },
    ],
    pageParams: [undefined, "x"],
  };
  const status = {
    id: "b",
    email: "b@example.com",
    role: "user" as const,
    is_active: false,
    updated_at: "2026-12-05T00:00:00Z",
  };

  it("hanya akun itu yang berubah; data lama tidak diubah", () => {
    const next = patchAccountPages(data, status);

    expect(next?.pages[0].data[1]).toEqual({
      ...b,
      is_active: false,
      updated_at: "2026-12-05T00:00:00Z",
    });
    expect(b.is_active).toBe(true);
    expect(next?.pages[0].data[0]).toBe(a);
    expect(next?.pages[1].data[0]).toBe(c);
    expect(next?.pageParams).toBe(data.pageParams);
    expect(next?.pages[0].next_cursor).toBe("x");
  });

  it("cache yang belum ada dibiarkan kosong", () => {
    expect(patchAccountPages(undefined, status)).toBeUndefined();
  });
});

describe("patchPages", () => {
  it("menempel sebagian field ke baris dengan id itu saja", () => {
    const data = {
      pages: [{ data: [account("a"), account("b")], next_cursor: null }],
      pageParams: [undefined],
    };

    const next = patchPages(data, "a", { email: "baru@example.com" });

    expect(next?.pages[0].data[0].email).toBe("baru@example.com");
    expect(next?.pages[0].data[0].role).toBe("user");
    expect(next?.pages[0].data[1]).toBe(data.pages[0].data[1]);
    expect(data.pages[0].data[0].email).toBe("a@example.com");
  });
});
