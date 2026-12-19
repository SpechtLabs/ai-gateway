"use client";

import "./globals.css";

// Replaces the page when even the frame around it fails. The one built into
// Next.js uses inline styles, which the Content-Security-Policy forbids.
export default function GlobalError() {
  return (
    <html lang="en">
      <body className="p-8">
        <h1 className="text-title font-semibold">The page stopped working</h1>
        <p className="mt-2">Reload it. If it happens again, report what you did before.</p>
      </body>
    </html>
  );
}
