import { describe, expect, it } from "vitest";

import { belongsTo } from "@/lib/roles";

describe("belongsTo", () => {
  it.each(["/user", "/user/transfer", "/user?tab=riwayat"])(
    "%s milik user",
    (path) => {
      expect(belongsTo("user", path)).toBe(true);
    },
  );

  it.each(["/admin", "/username", "//situs-lain.com/user", "/", "user"])(
    "%s bukan milik user",
    (path) => {
      expect(belongsTo("user", path)).toBe(false);
    },
  );
});
