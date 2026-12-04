import { ServerFrame } from "./frame";

// One server's pages: its header and tabs around each.
const ServerLayout = ({ children }: { children: React.ReactNode }) => {
  return <ServerFrame>{children}</ServerFrame>;
};

export default ServerLayout;
