import type { Metadata } from "next";
import { WeddingStory } from "@/components/wedding/WeddingStory";
import "./wedding.css";

// Anniversary greeting for a couple: a private gift page opened by link.
// It has its own look (no site header/footer) and is not indexed.

const TITLE = "С годовщиной свадьбы!";
const DESCRIPTION = "Четыре кадра о вас двоих. И ещё один, в самом конце.";

export const metadata: Metadata = {
  title: { absolute: TITLE },
  description: DESCRIPTION,
  robots: { index: false, follow: false },
  openGraph: { title: TITLE, description: DESCRIPTION, images: [{ url: "/wedding/og.jpg", width: 1200, height: 630 }] },
  twitter: { card: "summary_large_image", title: TITLE, description: DESCRIPTION, images: ["/wedding/og.jpg"] },
};

export default function WeddingPage() {
  return <WeddingStory />;
}
