import { PaymentList } from "@/components/merchant/payment-list";
import { RefundList } from "@/components/merchant/refund-list";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useUrlFilters } from "@/hooks/use-url-filters";

const tabs = ["payments", "refunds"] as const;
type Tab = (typeof tabs)[number];

/**
 * Invoice dan riwayat refund dalam dua tab. Tab aktif disimpan di URL (`/merchant?tab=refunds`):
 * bertahan saat reload dan bisa dibuka langsung. Nilai tak dikenal kembali ke tab invoice. Isi
 * tab yang tidak aktif tidak dirender, jadi riwayat refund baru diminta saat tabnya dibuka.
 */
export function MerchantActivity() {
  const { get, update } = useUrlFilters<"tab">();
  const tab: Tab = tabs.find((t) => t === get("tab")) ?? "payments";

  return (
    <Tabs
      value={tab}
      onValueChange={(value) => {
        update({ tab: value === "payments" ? "" : value });
      }}
      className="gap-4"
    >
      <TabsList>
        <TabsTrigger value="payments">Payment request</TabsTrigger>
        <TabsTrigger value="refunds">Refund</TabsTrigger>
      </TabsList>
      <TabsContent value="payments">
        <PaymentList />
      </TabsContent>
      <TabsContent value="refunds">
        <RefundList />
      </TabsContent>
    </Tabs>
  );
}
