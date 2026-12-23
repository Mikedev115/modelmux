//go:build race

package server

// raceSlowdown widens a time limit for the race detector, under which byte
// loops run ten times slower and more.
const raceSlowdown = 10
