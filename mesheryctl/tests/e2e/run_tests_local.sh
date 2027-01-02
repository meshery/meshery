#!/bin/bash

# Setup up mesheryctl
MESHERYCTL_FILE="mesheryctl"

# Default build flag value
BUILD_FLAG=false

# Default bats file path value
BATS_FILE=""

# Get parsed build flag
while getopts "f:b" opt; do
   case "$opt" in
      f) FILE="$OPTARG" ;;
      b) BUILD_FLAG=true ;;
      \?) 
      echo -e "\nUsage: $0 [-f filename: to specify single bat file to run] [-b: to rebuild binary] " 
      exit 1 ;;
   esac
done

check_bin_file() {
   if [ -f "../../$MESHERYCTL_FILE" ]; then
      echo "$MESHERYCTL_FILE Binary file found..."
      if $BUILD_FLAG; then
         echo -e "\nBuild flag parsed, rebuilding $MESHERYCTL_FILE binary..."
         build_bin
      fi
   else
      echo -e "$MESHERYCTL_FILE Binary file not found.. Attempting to build binary...\n"
      build_bin
   fi
}

build_bin() {
   cd ../../

   if ! make; then
      echo "X Build failed. Check for errors or dependencies."
      exit 1
   fi

   if [ -f "$MESHERYCTL_FILE" ]; then
      echo "√ $MESHERYCTL_FILE Build successful..."
      cd tests/e2e
   else
      echo "X Build failed. Binary file not found."
      return 1
   fi
}

main() {
   check_bin_file

   export E2E_HELPERS_PATH="$(pwd)/helpers"
   export BATS_LIB_PATH="$(pwd)/helpers/bats-libs"
   export BATS_TEST_DIRNAME=""

   # Own the directory for this run; never delete a caller-provided path.
   temp_data_dir=$(mktemp -d) || exit 1
   export TEMP_DATA_DIR="$temp_data_dir"
   trap 'rm -rf -- "$temp_data_dir"' EXIT

   # Run suite setup
   source ./setup_suite.bash

   # Run tests
   # Uncomment the following line to enable junit format output
   # FORMATTER="--formatter tap"

   # --print-output-on-failure surfaces each failing test's captured $output /
   # $stderr (mirrors CI, and feeds the Allure failure attachment via
   # bats-to-allure.js), so local failures are debuggable too.
   if [[ -z "$FILE" ]]; then
      echo "Running all E2E tests."
      bats $FORMATTER --print-output-on-failure *-*/*.bats
   else
      if [[ "$FILE" == *.bats && -f "$FILE" ]]; then
         echo "Running E2E for specified file: $FILE"
         bats $FORMATTER --print-output-on-failure $FILE
      else
         echo "X Invalid file format or file not found"
         exit 1
      fi
   fi

   test_result=$?

   exit $test_result
}

main
