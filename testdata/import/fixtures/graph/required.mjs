// A module without top-level await whose graph has one: require does not take it.
import './required_tla.mjs';
export const value = 1;
