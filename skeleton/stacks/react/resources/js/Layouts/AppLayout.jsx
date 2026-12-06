import { Head, Link, usePage } from "@inertiajs/react";

// The page shell: top links and the flash message (shared props from
// InertiaServiceProvider).
export default function AppLayout({ title, children }) {
  const { auth, flash } = usePage().props;
  return (
    <>
      <Head title={title} />
      <nav className="top-nav">
        {auth.user ? (
          <>
            <Link href="/dashboard">Dashboard</Link>
            <Link href="/logout" method="post" as="button" className="link-button">
              Log out
            </Link>
          </>
        ) : (
          <>
            <Link href="/login">Log in</Link>
            <Link href="/register">Register</Link>
          </>
        )}
      </nav>
      {flash.status && (
        <div className="flash" role="status">
          {flash.status}
        </div>
      )}
      {children}
    </>
  );
}
