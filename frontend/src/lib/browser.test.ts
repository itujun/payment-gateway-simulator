// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";

import { redirectTo } from "@/lib/browser";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("redirectTo", () => {
  it("HTTPS: browser pindah ke URL itu", () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { assign });

    redirectTo("https://app.sandbox.midtrans.com/snap/v4/redirection/abc");

    expect(assign).toHaveBeenCalledWith(
      "https://app.sandbox.midtrans.com/snap/v4/redirection/abc",
    );
  });

  it.each([
    "http://app.sandbox.midtrans.com/snap",
    "javascript:alert(1)",
    "data:text/html,hai",
  ])("%s ditolak tanpa pindah halaman", (url) => {
    const assign = vi.fn();
    vi.stubGlobal("location", { assign });

    expect(() => {
      redirectTo(url);
    }).toThrow("redirect ditolak");
    expect(assign).not.toHaveBeenCalled();
  });
});
