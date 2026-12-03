import { Place } from "../place";

const RestPage = async ({
  params
}: {
  params: Promise<{ rest: string[] }>;
}) => {
  const { rest } = await params;
  return <Place pathname={`/${rest.map(decodeURIComponent).join("/")}`} />;
};

export default RestPage;
