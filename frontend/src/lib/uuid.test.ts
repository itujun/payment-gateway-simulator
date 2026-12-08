import { describe, expect, it } from "vitest";

import { isUuid } from "@/lib/uuid";

describe("isUuid", () => {
  it.each([
    "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",
    "0196B3F2-7C1E-7D4A-9E1F-3A5B6C7D8E9F",
  ])("menerima %s", (value) => {
    expect(isUuid(value)).toBe(true);
  });

  it.each([
    "",
    "abc",
    "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9",
    "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f0",
    "0196b3f27c1e7d4a9e1f3a5b6c7d8e9f",
    "0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9g",
    " 0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",
    "../0196b3f2-7c1e-7d4a-9e1f-3a5b6c7d8e9f",
  ])("menolak %j", (value) => {
    expect(isUuid(value)).toBe(false);
  });
});
