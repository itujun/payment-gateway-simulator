import { describe, expect, it } from "vitest";

import { belongsTo } from "@/lib/roles";

describe("belongsTo", () => {
  it.each([
    "/user",
    "/user/transfer",
    "/user?tab=riwayat",
    "/pay/0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",
  ])("%s milik user", (path) => {
    expect(belongsTo("user", path)).toBe(true);
  });

  it.each([
    "/admin",
    "/username",
    "//situs-lain.com/user",
    "/",
    "user",
    "/payment",
  ])("%s bukan milik user", (path) => {
    expect(belongsTo("user", path)).toBe(false);
  });
});

describe("belongsTo untuk role lain", () => {
  it("/pay hanya milik user", () => {
    expect(belongsTo("merchant", "/pay/abc")).toBe(false);
    expect(belongsTo("admin", "/pay/abc")).toBe(false);
  });
});
