import type { Metadata } from "next";
import { SignIn } from "../forms";

export const metadata: Metadata = { title: "Sign in · Meridian" };

const SignInPage = () => {
  return <SignIn />;
};

export default SignInPage;
