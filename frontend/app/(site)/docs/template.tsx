'use client';

import { motion } from 'framer-motion';

// A template remounts on every navigation, so each page fades in.
export default function DocsTemplate({ children }: { children: React.ReactNode }) {
  return (
    <motion.div initial={{ opacity: 0, y: 10 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.28 }}>
      {children}
    </motion.div>
  );
}
