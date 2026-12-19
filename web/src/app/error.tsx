"use client";

import { ErrorNote } from "@/components/states";
import { ApiError } from "@/lib/api/client";

export default function PageError({ reset }: { error: Error; reset: () => void }) {
  return (
    <ErrorNote
      error={
        new ApiError(0, "This page stopped working.", ["Try again. If it happens again, report what you did before."])
      }
      retry={reset}
    />
  );
}
