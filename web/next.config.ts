import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  experimental: {
    // A page segment holds no data, only the view that asks the API from
    // the browser, so the router may keep it: going back to a page needs no
    // round trip to the server. Its data is React Query's to keep fresh.
    staleTimes: { dynamic: 300 }
  }
};

export default nextConfig;
