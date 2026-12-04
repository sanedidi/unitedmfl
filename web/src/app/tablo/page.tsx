import type { Metadata } from "next";
import { Scoreboard } from "@/components/board/Scoreboard";
import "./tablo.css";

// Stadium big screen (1920×1080). One link per monitor: /tablo shows the match
// of the day by itself; /tablo?venue=Jar keeps it to one stadium. Not indexed.

export const metadata: Metadata = {
  title: "Tablo",
  robots: { index: false, follow: false },
};

export const dynamic = "force-dynamic";

export default async function TabloPage({ searchParams }: { searchParams: Promise<{ venue?: string; match?: string; sound?: string; demo?: string }> }) {
  const sp = await searchParams;
  return <Scoreboard venue={sp.venue || ""} matchId={Number(sp.match) || 0} sound={sp.sound !== "0"} demo={!!sp.demo && sp.demo !== "0"} />;
}
