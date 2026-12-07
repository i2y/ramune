'use strict';

const {
  codes: {
    ERR_WORKER_UNSUPPORTED_OPERATION,
  },
} = require('internal/errors');

function unavailable(name) {
  const unavailable = function unavailableInWorker() {
    throw new ERR_WORKER_UNSUPPORTED_OPERATION(name);
  };
  unavailable.disabled = true;
  return unavailable;
}

module.exports = {
  unavailable,
};
