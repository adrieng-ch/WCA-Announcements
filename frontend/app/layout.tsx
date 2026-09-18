import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "WCA Announcements",
  description:
    "Live round announcements per stage, with an end-of-competition planned-vs-actual export.",
};

export default function RootLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <html lang="en">
      <body className="bg-neutral-100 text-neutral-900 dark:bg-neutral-950 dark:text-neutral-100">
        {children}
      </body>
    </html>
  );
}
