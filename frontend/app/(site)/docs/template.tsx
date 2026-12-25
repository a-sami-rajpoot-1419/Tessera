'use client';

import { motion } from 'framer-motion';
import { useLayoutEffect, useRef } from 'react';

// A template remounts on every navigation, so each page fades in.
export default function DocsTemplate({ children }: { children: React.ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);

  // Next.js leaves the scroll position alone when the start of the new page is already on
  // screen, which would open it with the site header cut off.
  useLayoutEffect(() => {
    const top = ref.current?.getBoundingClientRect().top ?? 0;
    if (!window.location.hash && window.scrollY > 0 && top >= 0) window.scrollTo({ top: 0, behavior: 'instant' });
  }, []);

  return (
    <motion.div ref={ref} initial={{ opacity: 0, y: 10 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.28 }}>
      {children}
    </motion.div>
  );
}
