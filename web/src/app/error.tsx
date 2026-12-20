"use client";

import { PageHeader } from "@/components/states";
import { Button } from "@/components/ui/button";

export default function PageError({ reset }: { error: Error; reset: () => void }) {
  return (
    <div role="alert" className="flex flex-col items-start gap-6">
      <PageHeader
        title="This page stopped working"
        description="Something in it broke, which is our fault and not yours. Nothing you did before is lost. If it happens again, tell the people who run the gateway what you did just before."
      />
      <Button onClick={reset}>Try again</Button>
    </div>
  );
}
