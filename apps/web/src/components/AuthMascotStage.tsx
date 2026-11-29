"use client";

import { useEffect, useRef, useState } from "react";

export type AuthMascotStatus = "idle" | "submitting" | "error" | "success";

interface AuthMascotStageProps {
  isPasswordFocused: boolean;
  isPasswordVisible: boolean;
  isTypingUsername: boolean;
  status: AuthMascotStatus;
}

interface EyeOffset {
  x: number;
  y: number;
  lean: number;
}

export function AuthMascotStage({
  isPasswordFocused,
  isPasswordVisible,
  isTypingUsername,
  status,
}: AuthMascotStageProps) {
  const stageRef = useRef<HTMLDivElement>(null);
  const rafRef = useRef<number | null>(null);
  const [look, setLook] = useState<EyeOffset>({ x: 0, y: 0, lean: 0 });
  const [blink, setBlink] = useState<[boolean, boolean, boolean, boolean]>([
    false,
    false,
    false,
    false,
  ]);

  const isHiding = isPasswordFocused && !isPasswordVisible && status !== "error" && status !== "success";
  const isPeeking = isPasswordFocused && isPasswordVisible && status !== "error" && status !== "success";

  // Silky 60fps global cursor tracking throttled via requestAnimationFrame
  useEffect(() => {
    const onMove = (e: MouseEvent) => {
      if (rafRef.current !== null) return;
      rafRef.current = window.requestAnimationFrame(() => {
        rafRef.current = null;
        const el = stageRef.current;
        if (!el) return;
        const rect = el.getBoundingClientRect();
        const cx = rect.left + rect.width / 2;
        const cy = rect.top + rect.height / 2;
        const dx = e.clientX - cx;
        const dy = e.clientY - cy;
        const dist = Math.hypot(dx, dy);
        const angle = Math.atan2(dy, dx);
        const strength = Math.min(dist / 260, 1);
        const maxOffset = 6.5;
        setLook({
          x: Math.cos(angle) * maxOffset * strength,
          y: Math.sin(angle) * maxOffset * strength,
          lean: Math.max(-1, Math.min(1, dx / 420)) * 4,
        });
      });
    };

    window.addEventListener("mousemove", onMove, { passive: true });
    return () => {
      window.removeEventListener("mousemove", onMove);
      if (rafRef.current !== null) {
        window.cancelAnimationFrame(rafRef.current);
      }
    };
  }, []);

  // Staggered organic blinking for each character
  useEffect(() => {
    const timers: ReturnType<typeof setTimeout>[] = [];
    const scheduleBlink = (idx: number, baseDelay: number) => {
      const t = setTimeout(() => {
        setBlink((prev) => {
          const next = [...prev] as [boolean, boolean, boolean, boolean];
          next[idx] = true;
          return next;
        });
        const openT = setTimeout(() => {
          setBlink((prev) => {
            const next = [...prev] as [boolean, boolean, boolean, boolean];
            next[idx] = false;
            return next;
          });
          scheduleBlink(idx, 2600 + ((idx * 917) % 2100));
        }, 150);
        timers.push(openT);
      }, baseDelay);
      timers.push(t);
    };

    scheduleBlink(0, 1800);
    scheduleBlink(1, 2900);
    scheduleBlink(2, 3700);
    scheduleBlink(3, 2400);

    return () => {
      timers.forEach((t) => clearTimeout(t));
    };
  }, []);

  // Compute effective pupil direction depending on interaction state
  const pupilX = isPeeking ? 5.5 : isTypingUsername ? 4.5 : look.x;
  const pupilY = isPeeking ? 1.5 : isTypingUsername ? 1 : look.y;
  const bodyLean = isHiding ? 0 : isPeeking ? 3.5 : isTypingUsername ? 2.5 : look.lean;

  const caption =
    status === "success"
      ? "Welcome back to your vault!"
      : status === "error"
        ? "Hmm, those credentials didn't match."
        : isHiding
          ? "Politely looking away while you type..."
          : isPeeking
            ? "Wait, we can see your password now 👀"
            : isTypingUsername
              ? "Ready when you are..."
              : "Move your cursor — they're watching!";

  return (
    <div
      ref={stageRef}
      className="relative flex flex-1 flex-col items-center justify-center px-6 py-10 select-none"
    >
      {/* Floating cursor accent decoration */}
      <div className="rv-cursor-float pointer-events-none absolute top-14 left-12 hidden opacity-80 lg:block">
        <svg width="26" height="26" viewBox="0 0 24 24" fill="none" aria-hidden="true">
          <path
            d="M4 4L10 20L12.5 13.8L18.5 11.5L4 4Z"
            className="fill-stone-900 stroke-stone-900 dark:fill-zinc-200 dark:stroke-zinc-200"
            strokeWidth="1.8"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      </div>

      {/* Character Troupe Stage */}
      <div
        className={`relative h-[290px] w-[350px] max-w-full transition-transform duration-300 ${
          status === "error" ? "rv-mascot-shake" : ""
        }`}
        style={{ perspective: "900px" }}
      >
        {/* Subtle studio ground shadow */}
        <div className="pointer-events-none absolute right-5 bottom-[-10px] left-3 h-7 rounded-full bg-black/15 blur-md dark:bg-black/55" />

        {/* 1. Tall Purple Block (back-center, tallest) */}
        <div
          className={`absolute bottom-0 left-[94px] z-[2] h-[248px] w-[116px] origin-bottom rounded-t-[20px] rounded-b-[12px] bg-gradient-to-b from-[#7C6BF2] to-[#5E4CE6] shadow-[inset_0_1px_0_rgba(255,255,255,0.28),0_18px_36px_-14px_rgba(94,76,230,0.45)] transition-transform duration-500 ease-[cubic-bezier(0.34,1.56,0.64,1)] ${
            status === "success" ? "rv-mascot-jump" : ""
          }`}
          style={{
            transform: isHiding
              ? "rotateY(180deg) rotate(-6deg)"
              : `skewX(${-bodyLean * 0.7}deg)`,
            animationDelay: status === "success" ? "80ms" : undefined,
          }}
        >
          <div
            className={`absolute top-[46px] left-1/2 flex -translate-x-1/2 flex-col items-center transition-all duration-300 ${
              isHiding ? "scale-75 opacity-0" : "opacity-100"
            }`}
          >
            <div className="flex gap-5">
              {[0, 1].map((eyeIdx) => (
                <div
                  key={eyeIdx}
                  className="relative flex h-[22px] w-[22px] items-center justify-center overflow-hidden rounded-full bg-white shadow-inner transition-transform duration-150"
                  style={{ transform: blink[1] ? "scaleY(0.12)" : "scaleY(1)" }}
                >
                  <div
                    className="h-[10px] w-[10px] rounded-full bg-[#151524] transition-transform duration-75 ease-out"
                    style={{
                      transform: `translate(${pupilX * 0.85}px, ${pupilY * 0.85}px)`,
                    }}
                  >
                    <span className="mt-[1.5px] ml-[1.5px] block h-[3px] w-[3px] rounded-full bg-white/90" />
                  </div>
                </div>
              ))}
            </div>
            {/* Mouth */}
            <div
              className={`mt-3.5 transition-all duration-300 ${
                status === "error"
                  ? "h-[3px] w-[22px] -rotate-12 rounded-full bg-[#151524]"
                  : status === "success"
                    ? "h-[13px] w-[26px] rounded-b-full border-[3px] border-t-0 border-[#151524]"
                    : isPeeking
                      ? "h-[9px] w-[9px] rounded-full bg-[#151524]"
                      : "h-[3px] w-[20px] rounded-full bg-[#151524]"
              }`}
            />
          </div>
        </div>

        {/* 2. Sleek Obsidian Short Block (front-center) */}
        <div
          className={`absolute bottom-0 left-[188px] z-[3] h-[142px] w-[70px] origin-bottom rounded-t-[14px] rounded-b-[10px] border border-white/[0.12] bg-gradient-to-b from-[#232536] to-[#11121B] shadow-[inset_0_1px_0_rgba(255,255,255,0.14),0_14px_28px_-10px_rgba(0,0,0,0.65)] transition-transform duration-500 ease-[cubic-bezier(0.34,1.56,0.64,1)] ${
            status === "success" ? "rv-mascot-jump" : ""
          }`}
          style={{
            transform: isHiding
              ? "rotateY(180deg) rotate(4deg)"
              : `skewX(${-bodyLean * 0.9}deg)`,
            animationDelay: status === "success" ? "160ms" : undefined,
          }}
        >
          <div
            className={`absolute top-[36px] left-1/2 flex -translate-x-1/2 flex-col items-center transition-all duration-300 ${
              isHiding ? "scale-75 opacity-0" : "opacity-100"
            }`}
          >
            <div className="flex gap-3">
              {[0, 1].map((eyeIdx) => (
                <div
                  key={eyeIdx}
                  className="relative flex h-[16px] w-[16px] items-center justify-center overflow-hidden rounded-full bg-white transition-transform duration-150"
                  style={{ transform: blink[2] ? "scaleY(0.12)" : "scaleY(1)" }}
                >
                  <div
                    className="h-[7.5px] w-[7.5px] rounded-full bg-[#11121B] transition-transform duration-75 ease-out"
                    style={{
                      transform: `translate(${pupilX * 0.65}px, ${pupilY * 0.65}px)`,
                    }}
                  />
                </div>
              ))}
            </div>
            <div
              className={`mt-3 transition-all duration-300 ${
                status === "error"
                  ? "h-[6px] w-[14px] rounded-t-full border-2 border-b-0 border-white/80"
                  : status === "success"
                    ? "h-[8px] w-[16px] rounded-b-full border-2 border-t-0 border-white/90"
                    : "h-[2px] w-[12px] rounded-full bg-white/60"
              }`}
            />
          </div>
        </div>

        {/* 3. Cheerful Golden Pill (right side) */}
        <div
          className={`absolute bottom-0 left-[244px] z-[2] h-[164px] w-[96px] origin-bottom rounded-t-[48px] rounded-b-[14px] bg-gradient-to-b from-[#FDE047] to-[#F59E0B] shadow-[inset_0_1px_0_rgba(255,255,255,0.45),0_16px_32px_-12px_rgba(245,158,11,0.4)] transition-transform duration-500 ease-[cubic-bezier(0.34,1.56,0.64,1)] ${
            status === "success" ? "rv-mascot-jump" : ""
          }`}
          style={{
            transform: isHiding
              ? "rotateY(180deg) rotate(5deg)"
              : `skewX(${-bodyLean * 0.6}deg)`,
            animationDelay: status === "success" ? "120ms" : undefined,
          }}
        >
          <div
            className={`absolute top-[42px] left-1/2 flex -translate-x-1/2 flex-col items-center transition-all duration-300 ${
              isHiding ? "scale-75 opacity-0" : "opacity-100"
            }`}
          >
            <div className="flex gap-4">
              {[0, 1].map((eyeIdx) => (
                <div
                  key={eyeIdx}
                  className="relative flex h-[18px] w-[18px] items-center justify-center overflow-hidden rounded-full bg-white shadow-inner transition-transform duration-150"
                  style={{ transform: blink[3] ? "scaleY(0.12)" : "scaleY(1)" }}
                >
                  <div
                    className="h-[8.5px] w-[8.5px] rounded-full bg-[#151524] transition-transform duration-75 ease-out"
                    style={{
                      transform: `translate(${pupilX * 0.72}px, ${pupilY * 0.72}px)`,
                    }}
                  />
                </div>
              ))}
            </div>
            {/* Beak/smile */}
            <div
              className={`mt-3 transition-all duration-300 ${
                status === "error"
                  ? "h-[8px] w-[16px] rounded-t-full border-[2.5px] border-b-0 border-[#151524]"
                  : "h-[8px] w-[18px] rounded-b-full border-[2.5px] border-t-0 border-[#151524]"
              }`}
            />
          </div>
        </div>

        {/* 4. Warm Coral-Orange Semicircle Dome (front-left, iconic anchor) */}
        <div
          className={`absolute bottom-0 left-[6px] z-[4] h-[160px] w-[212px] origin-bottom rounded-t-[120px] rounded-b-[14px] bg-gradient-to-br from-[#FF8C42] via-[#FF6E31] to-[#EA580C] shadow-[inset_0_2px_0_rgba(255,255,255,0.32),0_20px_38px_-14px_rgba(234,88,12,0.45)] transition-transform duration-500 ease-[cubic-bezier(0.34,1.56,0.64,1)] ${
            status === "success" ? "rv-mascot-jump" : ""
          }`}
          style={{
            transform: isHiding
              ? "rotateY(180deg)"
              : `skewX(${-bodyLean * 0.45}deg)`,
          }}
        >
          <div
            className={`absolute top-[46px] left-1/2 flex -translate-x-1/2 flex-col items-center transition-all duration-300 ${
              isHiding ? "scale-75 opacity-0" : "opacity-100"
            }`}
          >
            <div className="flex gap-6">
              {[0, 1].map((eyeIdx) => (
                <div
                  key={eyeIdx}
                  className="relative flex h-[28px] w-[28px] items-center justify-center overflow-hidden rounded-full bg-white shadow-inner transition-transform duration-150"
                  style={{ transform: blink[0] ? "scaleY(0.1)" : "scaleY(1)" }}
                >
                  <div
                    className="h-[13px] w-[13px] rounded-full bg-[#151524] transition-transform duration-75 ease-out"
                    style={{
                      transform: `translate(${pupilX}px, ${pupilY}px)`,
                    }}
                  >
                    <span className="mt-[2px] ml-[2px] block h-[4px] w-[4px] rounded-full bg-white/95" />
                  </div>
                </div>
              ))}
            </div>

            {/* Subtle warm blush cheeks */}
            <div className="pointer-events-none absolute top-[26px] flex w-[124px] justify-between">
              <span className="h-[8px] w-[18px] rounded-full bg-rose-200/45 blur-[1px]" />
              <span className="h-[8px] w-[18px] rounded-full bg-rose-200/45 blur-[1px]" />
            </div>

            {/* Smile / Frown */}
            <div
              className={`mt-3.5 transition-all duration-300 ${
                status === "error"
                  ? "mt-4 h-[14px] w-[30px] rounded-t-full border-[3.5px] border-b-0 border-[#151524]"
                  : status === "success"
                    ? "h-[18px] w-[36px] rounded-b-full bg-[#151524]"
                    : "h-[14px] w-[30px] rounded-b-full border-[3.5px] border-t-0 border-[#151524]"
              }`}
            />
          </div>
        </div>
      </div>

      {/* Playful Status Pill */}
      <div className="mt-9 inline-flex items-center gap-2 rounded-full border border-stone-200/90 bg-white/85 px-4 py-1.5 text-xs font-medium text-stone-600 shadow-xs backdrop-blur-md transition-all dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-300">
        <span
          className={`h-1.5 w-1.5 rounded-full transition-colors ${
            status === "success"
              ? "bg-emerald-500"
              : status === "error"
                ? "bg-rose-500"
                : isHiding
                  ? "bg-sky-500"
                  : isPeeking
                    ? "bg-amber-400"
                    : "bg-emerald-400"
          }`}
        />
        {caption}
      </div>
    </div>
  );
}
