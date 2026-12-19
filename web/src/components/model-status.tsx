import { CircleCheck, CircleX, Lock, TriangleAlert } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import type { Model } from "@/lib/api/types.gen";
import { availability } from "@/lib/models";

/** Whether the person can use the model now, in one badge. */
export function ModelStatus({ model, now }: { model: Model; now: number }) {
  switch (availability(model, now)) {
    case "locked":
      return (
        <Badge variant="outline" title="You aren't in a group that may use it">
          <Lock aria-hidden />
          Ask for access
        </Badge>
      );
    case "down":
      return (
        <Badge variant="critical" title="Every provider is skipped after errors">
          <CircleX aria-hidden />
          Unavailable
        </Badge>
      );
    case "degraded":
      return (
        <Badge variant="warning" title="A provider is skipped after errors. Requests go to the next one.">
          <TriangleAlert aria-hidden />
          On failover
        </Badge>
      );
    default:
      return (
        <Badge variant="good">
          <CircleCheck aria-hidden />
          Available
        </Badge>
      );
  }
}
