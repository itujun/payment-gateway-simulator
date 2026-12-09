import { AdminTransactionList } from "@/components/admin/admin-transaction-list";

/** `/admin/transactions`: ledger seluruh platform (wallet dan merchant), hanya membaca. */
export function AdminTransactionsPage() {
  return (
    <section className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold tracking-tight">Transaksi</h1>
        <p className="text-sm text-muted-foreground">
          Semua perubahan saldo wallet dan merchant, terbaru lebih dulu. Ledger
          tidak bisa diubah; setiap baris mencatat saldo pemiliknya sesudah
          transaksi.
        </p>
      </div>
      <AdminTransactionList />
    </section>
  );
}
