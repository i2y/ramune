package ramune

// jsArray is a Go value that becomes a JavaScript Array whose elements are
// its elements, each converted as goToJS converts it: a []byte becomes a
// Uint8Array and a string a string with its bytes, where []any and other
// slices cross as JSON, which carries neither. The natives of the runtime's
// Node.js bindings return their compound results as jsArrays.
type jsArray []any
