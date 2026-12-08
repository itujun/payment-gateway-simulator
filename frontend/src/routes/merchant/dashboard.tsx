import { PlusIcon } from "lucide-react";
import { Link } from "react-router";

import { ApiKeyCard } from "@/components/merchant/api-key-card";
import { MerchantActivity } from "@/components/merchant/merchant-activity";
import { MerchantBalanceCard } from "@/components/merchant/merchant-balance-card";
import { WebhookSettings } from "@/components/merchant/webhook-settings";
import { Button } from "@/components/ui/button";

export function MerchantDashboardPage() {
  return (
    <section className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-2xl font-semibold tracking-tight">
          Dashboard Merchant
        </h1>
        <Button asChild>
          <Link to="/merchant/payments/new">
            <PlusIcon aria-hidden />
            Buat invoice
          </Link>
        </Button>
      </div>
      <div className="grid gap-8 lg:grid-cols-[minmax(0,24rem)_minmax(0,1fr)] lg:items-start">
        <div className="flex flex-col gap-6">
          <MerchantBalanceCard />
          <ApiKeyCard />
          <WebhookSettings />
        </div>
        <MerchantActivity />
      </div>
    </section>
  );
}
