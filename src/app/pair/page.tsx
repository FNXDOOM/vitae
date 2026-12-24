import { BrandMark } from "@/components/brand-mark";
import { verifySession } from "@/lib/auth/session";

import { ApprovalForm } from "./approval-form";

export default async function PairPage({ searchParams }: PageProps<"/pair">) {
  await verifySession();
  const { id } = await searchParams;
  return (
    <main className="grid min-h-screen place-items-center bg-surface px-6 py-12">
      <section className="flex w-full max-w-[400px] flex-col gap-5">
        <BrandMark className="size-10" />
        <h1 className="font-serif text-[30px] leading-tight">Connect your phone</h1>
        {typeof id === "string" && /^pair_[a-f0-9]{32}$/.test(id) ? (
          <ApprovalForm key={id} id={id} />
        ) : (
          <p>Open Settings in Vitae on your phone and start a new pairing.</p>
        )}
      </section>
    </main>
  );
}
