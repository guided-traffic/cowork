/**
 * Runs before every unit-test file (`setupFiles` in angular.json); the files of a worker share one
 * window (the builder's `isolate` is off), so it answers once per window.
 *
 * The unit tests run as a person who prefers reduced motion. jsdom computes the styles PrimeNG's
 * theme puts in the document since jsdom 31, so a dialog's leave animation has a duration there, but
 * jsdom never plays it and never fires its `animationend`: PrimeNG's motion then removes the dialog
 * only when its fallback timer runs out, after the test looked. With reduced motion PrimeNG skips
 * the animation (its motion's `safe` default), and a dialog leaves the DOM in the same change, as
 * the tests read it. jsdom answers every `prefers-reduced-motion` query with `no-preference` and
 * takes no option for it, so the query is answered here; every other query is jsdom's own. The
 * end-to-end suite runs with reduced motion too (docs/adr/0056 D7): no tier plays the animations.
 *
 * A test that replaces `window.matchMedia` puts back what it found (`vi.stubGlobal` with
 * `vi.unstubAllGlobals`, or the property's descriptor), never deletes it.
 */
type MatchMedia = typeof window.matchMedia & { prefersReducedMotion?: true };

const reducedMotion = /\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)/;
const jsdomMatchMedia = window.matchMedia as MatchMedia | undefined;

if (typeof jsdomMatchMedia !== 'function') {
  throw new Error('window.matchMedia is missing: jsdom 31.1 or later has it, or a test deleted it');
}

if (!jsdomMatchMedia.prefersReducedMotion) {
  const answer: MatchMedia = (query: string): MediaQueryList => {
    const list = jsdomMatchMedia.call(window, query);
    if (!reducedMotion.test(query)) {
      return list;
    }
    return new Proxy(list, {
      get(target, property) {
        if (property === 'matches') {
          return true;
        }
        const value: unknown = Reflect.get(target, property, target);
        return typeof value === 'function' ? value.bind(target) : value;
      },
    });
  };
  answer.prefersReducedMotion = true;
  window.matchMedia = answer;
}
