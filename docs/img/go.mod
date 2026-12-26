// This file keeps docs/img out of the module zip of piezotone. With the
// images in Git LFS, Go on a machine with git-lfs would zip the images and the
// Go proxy would zip the pointers, and the checksums would differ.
module github.com/cr2007/piezotone/docs/img

go 1.27
