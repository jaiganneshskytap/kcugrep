% SKYGREP(1)

# NAME

skygrep - Search nlog from the command line

# SYNOPSIS

**skygrep** [*OPTIONS*] *EXPRESSION*

# DESCRIPTION

**skygrep** searches nlog for the given environment for messages containing a match to the given *EXPRESSION*.
  
  
By default, **skygrep** searches prod nlog, with a timeframe of 30s ago to now.
You can change that behavior with the **-E**/**--environment** (or **-U**/**--url**) and the various date switches desribed above.  
  
Elasticsearch queries treat some characters specially, which are:
'\\', '+', '-', '&&', '||', '!', '(', ')', '[', ']', '^', '"', '~', ':', '/', and the space character (' ').
So if you have a string you are searching that contains those characters, the results will not not be what you expect.
You can either try escaping the special characters with \ or by passing in your string with double quotes.
If you turn on "magic braces" (**-m**/**--magic-braces**) you can wrap your *EXPRESSION* with [[ ]] like [[special-string]] and it will do the escaping for you.

# OPTIONS
**Generic Program Information**  
\   **-h**, **--help** Print a usage message and then exit

**Optional Arguments**  

\   **-E** *ENVIRONMENT*, **--environment** *ENVIRONMENT*  
\   \   Select which environment to search. You can provide *integ*, *test*, or *prod* for the *ENVIRONMENT* argument (prod is default)  
  
\   **-U** *URL*, **--url** *URL*  
\   \   Provide the custom *URL* of an elasticsearch cluster  
  
\   **-N**, **-no-separator**  
\   \   No separator between log messages. (Same as **-t** '$message')  
  
\   **-c**, **--count**,  
\   \   Return the count of results, instead of the results

**Date Range Arguments**

\   **-s** *START_TIME*, **--start-time** *START_TIME*  
\   \   Set log search interval start time, by default '30 seconds ago'  
  
\   **-e** *END_TIME*, **--end-time** *END_TIME*
\   \   Set log search interval end time, by default now  
  
\   **-d** *DAY*, **--day** *DAY*  
\   \   Search particular day, say 'March 15' (conflics with start-time and end-time)  
  
\   **-f**, **--follow**  
\   \   Follow end-time and day options

**Query Arguments**
\   For most (except severity) you can specify wildcards containg * and ?  
  
\   **-Y** *SERVICE*, **--service** *SERVICE*, **--svc** *SERVICE*  
\   \   Search for particular service logs  
  
\   **-H** *HOST*, **--host** *HOST*  
\   \   Search for particular host  
  
\   **-C** *CONTEXT_STRING*, **--context-string** *CONTEXT_STRING*, **--ctx** *CONTEXT_STRING*  
\   \   Search for logs with particular context
  
\   **-S** *SEVERITY*, **--severity** *SEVERITY*, **--sev** *SEVERITY*  
\   \   Search logs with severity. Valid *SEVERITY* arguemnts are: alert, crit, err, warn, notice, info, debug  
  
\   **-R** *REGION*, **--region** *REGION*  
\   \   Search for logs in specific region  
  
\   **EXPRESSION**  
\   \   Lucene query string that will be AND'ed to all existing filters (https://lucene.apache.org/core/2_9_4/queryparsersyntax.html)

**Advanced Feature Arguments**
\   Utility flags for nlog developers  
  
\   **-V**, **--verbatim-output**  
\   \   Verbatim JSON output  
  
\   **--result-size** *RESULT_SIZE*  
\   \   Max amount of results to return, by default '5000'  
  
\   **-m**, **--magic-braces**  
\   \   Turn the double-brace [[ ]] magic on (defaults to off)

# NOTES

This manpage is kept up to date on a best effort basis. Please refer to **--help** for the latest list of options
