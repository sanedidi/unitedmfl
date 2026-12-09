import { Route, Routes } from "react-router";
import { Allowed } from "@/lib/auth";
import { tx } from "@/lib/i18n";
import { Empty } from "@/components/ui";
import { SocialList } from "./List";
import { SocialCompose } from "./Compose";
import { SocialAccounts } from "./Accounts";
import { SocialDetail } from "./Detail";

/** Ijtimoiy tarmoqlar: /social, /social/new, /social/accounts, /social/:id, /social/:id/edit */
export function SocialSection() {
  const no = <Empty title={tx("Bu amal uchun ruxsat yo‘q")} />;
  return (
    <Routes>
      <Route index element={<SocialList />} />
      <Route path="new" element={<Allowed to="create" otherwise={no}><SocialCompose /></Allowed>} />
      <Route path="accounts" element={<SocialAccounts />} />
      <Route path=":id" element={<SocialDetail />} />
      <Route path=":id/edit" element={<Allowed to="edit" otherwise={no}><SocialCompose /></Allowed>} />
    </Routes>
  );
}
