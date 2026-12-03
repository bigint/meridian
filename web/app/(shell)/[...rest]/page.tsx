import { Place } from "../place";

export default async function RestPage({
  params
}: {
  params: Promise<{ rest: string[] }>;
}) {
  const { rest } = await params;
  return <Place pathname={`/${rest.map(decodeURIComponent).join("/")}`} />;
}
