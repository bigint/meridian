const AuthLayout = ({ children }: Readonly<{ children: React.ReactNode }>) => {
  return (
    <div className="grid min-h-svh place-items-center bg-surface px-4">
      <main className="flex w-full justify-center py-12">{children}</main>
    </div>
  );
};

export default AuthLayout;
