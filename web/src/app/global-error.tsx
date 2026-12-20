"use client";

import "./globals.css";

// Replaces the page when even the frame around it fails. The one built into
// Next.js uses inline styles, which the Content-Security-Policy forbids.
export default function GlobalError() {
  return (
    <html lang="en">
      <body>
        <div className="h-14 bg-band" />
        <main className="mx-auto max-w-[90rem] px-4 py-12 sm:px-6 lg:px-10">
          <h1 className="text-[2.5rem] leading-[1.1] font-extrabold">The page stopped working</h1>
          <p className="mt-3 max-w-prose text-muted-foreground">
            Load it again. If it happens again, tell the people who run the gateway what you did just before.
          </p>
        </main>
      </body>
    </html>
  );
}
