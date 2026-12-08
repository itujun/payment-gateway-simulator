import { describe, expect, it, vi } from "vitest";

// Zona mesin sengaja dibuat bukan WIB SEBELUM modul dimuat (impor dinamis, bukan `import` di atas
// yang selalu jalan duluan). Bila formatter lupa `timeZone`, jam ikut zona mesin dan test gagal,
// juga di laptop yang zonanya WIB. `vi.stubEnv` mengisi `process.env.TZ` (Node langsung memakainya)
// dan hanya berlaku untuk file ini.
vi.stubEnv("TZ", "America/New_York");
const { formatDateTime, isInvalidRange, isValidDay, wibDayRange } =
  await import("@/lib/datetime");

describe("formatDateTime", () => {
  it.each([
    ["2026-12-01T03:15:00Z", "1 Des 2026, 10.15 WIB"],
    // 18.30 UTC sudah lewat tengah malam di WIB: tanggalnya ikut berganti.
    ["2026-12-01T18:30:00Z", "2 Des 2026, 01.30 WIB"],
  ])("%s → %s", (iso, want) => {
    expect(formatDateTime(iso)).toBe(want);
  });
});

describe("isValidDay", () => {
  it.each(["2026-12-01", "2028-02-29", "2026-12-31"])("%s: sah", (day) => {
    expect(isValidDay(day)).toBe(true);
  });

  it.each([
    "",
    "2026-02-29", // 2026 bukan tahun kabisat
    "2026-02-31",
    "2026-13-01",
    "2026-12-1",
    "01-12-2026",
    "2026-12-01T00:00",
  ])("%j: tidak sah", (day) => {
    expect(isValidDay(day)).toBe(false);
  });
});

describe("wibDayRange", () => {
  it("from = 00:00 WIB hari pertama, to = 00:00 WIB hari SETELAH hari terakhir", () => {
    expect(wibDayRange("2026-12-01", "2026-12-07")).toEqual({
      from: "2026-12-01T00:00:00+07:00",
      to: "2026-12-08T00:00:00+07:00",
    });
  });

  it("hari terakhir di akhir bulan dan akhir tahun", () => {
    expect(wibDayRange("", "2026-11-30").to).toBe("2026-12-01T00:00:00+07:00");
    expect(wibDayRange("", "2026-12-31").to).toBe("2027-01-01T00:00:00+07:00");
    expect(wibDayRange("", "2028-02-28").to).toBe("2028-02-29T00:00:00+07:00");
  });

  it("satu hari: from dan to berjarak tepat 24 jam", () => {
    expect(wibDayRange("2026-12-05", "2026-12-05")).toEqual({
      from: "2026-12-05T00:00:00+07:00",
      to: "2026-12-06T00:00:00+07:00",
    });
  });

  it("kosong atau tidak sah diabaikan (tidak ikut dikirim)", () => {
    expect(wibDayRange("", "")).toEqual({});
    expect(wibDayRange("2026-02-31", "salah")).toEqual({});
    expect(wibDayRange("2026-12-01", "")).toEqual({
      from: "2026-12-01T00:00:00+07:00",
    });
  });
});

describe("isInvalidRange", () => {
  it.each([
    ["2026-12-02", "2026-12-01", true],
    ["2026-12-01", "2026-12-01", false],
    ["2026-12-01", "2026-12-02", false],
    // Urutan teks tetap benar saat bulan atau tahun berganti.
    ["2026-12-31", "2027-01-01", false],
    ["2026-12-01", "", false],
    ["", "2026-12-01", false],
  ])("%j sampai %j → %s", (from, to, want) => {
    expect(isInvalidRange(from, to)).toBe(want);
  });
});
